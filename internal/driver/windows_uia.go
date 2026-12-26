//go:build windows

package driver

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"syscall"
	"time"
)

const uiaHelperSource = `
using System;
using System.Collections.Generic;
using System.Runtime.InteropServices;
using System.Text;
using System.Windows;
using System.Windows.Automation;

class ActiloUIA {
    [DllImport("user32.dll")]
    static extern IntPtr GetForegroundWindow();

    [DllImport("user32.dll")]
    static extern int GetSystemMetrics(int nIndex);

    static readonly ControlType[] InteractiveTypes = {
        ControlType.Button, ControlType.SplitButton, ControlType.Edit, ControlType.Document,
        ControlType.Hyperlink, ControlType.TabItem, ControlType.MenuItem,
        ControlType.CheckBox, ControlType.ComboBox, ControlType.ListItem,
        ControlType.RadioButton, ControlType.Slider, ControlType.TreeItem
    };

    // More than fits on a normal screen, and still quick to read and to check.
    const int MaxControls = 400;

    static readonly Condition Wanted = new AndCondition(
        new OrCondition(Array.ConvertAll(InteractiveTypes, t => (Condition)new PropertyCondition(AutomationElement.ControlTypeProperty, t))),
        new PropertyCondition(AutomationElement.IsOffscreenProperty, false),
        new PropertyCondition(AutomationElement.IsEnabledProperty, true));

    // Everything is asked for in one call to the app. One call per control and
    // property would take many times longer.
    static CacheRequest Ask() {
        var ask = new CacheRequest();
        ask.Add(AutomationElement.NameProperty);
        ask.Add(AutomationElement.ControlTypeProperty);
        ask.Add(AutomationElement.BoundingRectangleProperty);
        ask.Add(AutomationElement.IsPasswordProperty);
        ask.Add(ValuePattern.ValueProperty);
        ask.AutomationElementMode = AutomationElementMode.None;
        return ask;
    }

    static string Esc(string s) {
        if (string.IsNullOrEmpty(s)) return "";
        var sb = new StringBuilder(s.Length + 8);
        foreach (char c in s) {
            if (c == '\\') sb.Append("\\\\");
            else if (c == '"') sb.Append("\\\"");
            else if (c == '\n') sb.Append(' ');
            else if (c == '\r') continue;
            else if (c == '\t') sb.Append(' ');
            else if (c < 32) continue;
            else sb.Append(c);
        }
        return sb.ToString();
    }

    static string ShortRole(string progId) {
        if (string.IsNullOrEmpty(progId)) return "Control";
        int idx = progId.LastIndexOf('.');
        return idx >= 0 ? progId.Substring(idx + 1) : progId;
    }

    // Returns false when there are more controls than it lists.
    static bool Collect(AutomationElement root, int sw, int sh, bool redactPwd, List<string> outJson) {
        AutomationElementCollection found;
        using (Ask().Activate()) found = root.FindAll(TreeScope.Descendants, Wanted);
        foreach (AutomationElement el in found) {
            var c = el.Cached;
            Rect r = c.BoundingRectangle;
            if (r.IsEmpty || r.Width < 6 || r.Height < 6 || r.Right <= 0 || r.Bottom <= 0 || r.Left >= sw || r.Top >= sh) continue;
            bool isPwd = c.IsPassword;
            string name = (c.Name ?? "").Trim();
            if (name.Length == 0 && c.ControlType != ControlType.Edit && !isPwd) continue;
            if (outJson.Count >= MaxControls) return false;
            if (name.Length > 80) name = name.Substring(0, 80);
            string val = "";
            if (isPwd) {
                val = redactPwd ? "[REDACTED]" : "";
            } else if (c.ControlType == ControlType.Edit) {
                val = (el.GetCachedPropertyValue(ValuePattern.ValueProperty) as string) ?? "";
                if (val.Length > 60) val = val.Substring(0, 60);
            }
            outJson.Add(string.Format(
                "{{\"id\":{0},\"role\":\"{1}\",\"label\":\"{2}\",\"value\":\"{3}\",\"x\":{4},\"y\":{5},\"width\":{6},\"height\":{7},\"redacted\":{8}}}",
                outJson.Count + 1, Esc(ShortRole(c.ControlType.ProgrammaticName)), Esc(name), Esc(val),
                Grid(r.Left + r.Width / 2.0, sw, 0), Grid(r.Top + r.Height / 2.0, sh, 0), Grid(r.Width, sw, 1), Grid(r.Height, sh, 1),
                isPwd ? "true" : "false"
            ));
        }
        return true;
    }

    static int Grid(double v, int size, int least) {
        return Math.Max(least, Math.Min(1000, (int)Math.Round(v / size * 1000.0)));
    }

    [DllImport("user32.dll")]
    static extern bool SetProcessDPIAware();

    static void Main(string[] args) {
        // Before anything asks for a size: otherwise the first list mixes real
        // pixels with a scaled screen size, and every position in it is off.
        SetProcessDPIAware();
        string line;
        while ((line = Console.ReadLine()) != null) {
            bool redact = line.Trim() != "0";
            var items = new List<string>();
            string state = "ok";
            try {
                IntPtr fg = GetForegroundWindow();
                int sw = Math.Max(1, GetSystemMetrics(0));
                int sh = Math.Max(1, GetSystemMetrics(1));
                if (fg != IntPtr.Zero && !Collect(AutomationElement.FromHandle(fg), sw, sh, redact, items)) state = "partial";
            } catch {
                state = "failed"; // the window closed or refused, so what is missing is unknown
            }
            Console.WriteLine("{\"state\":\"" + state + "\",\"elements\":[" + string.Join(",", items) + "]}");
            Console.Out.Flush();
        }
    }
}
`

type uiaBridge struct {
	mu     sync.Mutex
	cmd    *exec.Cmd
	stdin  io.WriteCloser
	stdout *bufio.Scanner
	broken bool

	command func() (*exec.Cmd, error) // the helper to start
	limit   time.Duration             // how long one answer may take
}

// uiaLimit leaves room for the helper to start on a busy computer, and for a
// window with many controls. An answer normally takes a few hundredths of a
// second.
const uiaLimit = 3 * time.Second

func newUIABridge() *uiaBridge {
	return &uiaBridge{command: uiaHelperCommand, limit: uiaLimit}
}

func uiaHelperCommand() (*exec.Cmd, error) {
	exePath, err := ensureUIAHelperBuilt()
	if err != nil {
		return nil, err
	}
	return exec.Command(exePath), nil
}

// Elements lists the controls of the window in front. It returns nothing on a
// computer that cannot run the helper, ErrControlsUnread when the window did not
// answer, and the first controls with ErrControlsPartial when there are too many.
func (u *uiaBridge) Elements(ctx context.Context, redactPasswords bool) ([]Element, error) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.broken {
		return nil, nil
	}
	if err := u.ensureRunning(); err != nil {
		u.broken = true
		return nil, nil
	}

	req := "1\n"
	if !redactPasswords {
		req = "0\n"
	}

	type res struct {
		elems []Element
		state string
		err   error
	}
	ch := make(chan res, 1)
	stdin, stdout := u.stdin, u.stdout
	go func() {
		if _, err := io.WriteString(stdin, req); err != nil {
			ch <- res{err: err}
			return
		}
		if !stdout.Scan() {
			err := stdout.Err()
			if err == nil {
				err = io.EOF
			}
			ch <- res{err: err}
			return
		}
		var answer struct {
			State    string    `json:"state"`
			Elements []Element `json:"elements"`
		}
		if err := json.Unmarshal(stdout.Bytes(), &answer); err != nil {
			ch <- res{err: err}
			return
		}
		ch <- res{elems: answer.Elements, state: answer.State}
	}()

	timer := time.NewTimer(u.limit)
	defer timer.Stop()
	select {
	case r := <-ch:
		if r.err != nil {
			u.resetLocked()
			return nil, ErrControlsUnread
		}
		switch r.state {
		case "failed":
			return r.elems, ErrControlsUnread
		case "partial":
			return r.elems, ErrControlsPartial
		}
		return r.elems, nil
	case <-timer.C:
		u.resetLocked()
		return nil, ErrControlsUnread
	case <-ctx.Done():
		// The answer still under way must not be taken for the next one.
		u.resetLocked()
		return nil, ctx.Err()
	}
}

func (u *uiaBridge) ensureRunning() error {
	if u.cmd != nil && u.cmd.Process != nil {
		return nil
	}
	cmd, err := u.command()
	if err != nil {
		return err
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000} // CREATE_NO_WINDOW
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	stdoutPipe, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	sc := bufio.NewScanner(stdoutPipe)
	sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	u.cmd = cmd
	u.stdin = stdin
	u.stdout = sc
	return nil
}

func (u *uiaBridge) resetLocked() {
	if u.stdin != nil {
		_ = u.stdin.Close()
	}
	if u.cmd != nil && u.cmd.Process != nil {
		_ = u.cmd.Process.Kill()
		_ = u.cmd.Wait()
	}
	u.cmd = nil
	u.stdin = nil
	u.stdout = nil
}

func ensureUIAHelperBuilt() (string, error) {
	baseDir, err := os.UserCacheDir()
	if err != nil || baseDir == "" {
		baseDir = os.TempDir()
	}
	dir := filepath.Join(baseDir, "Actilo")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	exePath := filepath.Join(dir, "actilo-uia-v4.exe")
	if st, err := os.Stat(exePath); err == nil && st.Size() > 0 {
		return exePath, nil
	}

	cscPath := `C:\Windows\Microsoft.NET\Framework64\v4.0.30319\csc.exe`
	if _, err := os.Stat(cscPath); err != nil {
		return "", fmt.Errorf("csc.exe not found")
	}

	srcPath := filepath.Join(dir, "actilo-uia-v4.cs")
	if err := os.WriteFile(srcPath, []byte(uiaHelperSource), 0o600); err != nil {
		return "", err
	}

	refBase := `C:\Windows\Microsoft.NET\Framework64\v4.0.30319\WPF`
	cmd := exec.Command(cscPath,
		"/nologo",
		"/optimize+",
		"/target:exe",
		"/out:"+exePath,
		"/r:"+filepath.Join(refBase, "UIAutomationClient.dll"),
		"/r:"+filepath.Join(refBase, "UIAutomationTypes.dll"),
		"/r:"+filepath.Join(refBase, "WindowsBase.dll"),
		srcPath,
	)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
	out, err := cmd.CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("compile uia helper: %w (%s)", err, string(out))
	}
	return exePath, nil
}
