package dsl

import (
	"errors"
	"strings"
	"testing"
)

func TestParseBatchAndAllCommands(t *testing.T) {
	input := `
# comment line
say Navigating to form
click_element 4
move 250,400 balanced
click 500,600 right 2 sensitive
drag 100,100 300,400
scroll 500,500 down 5
type "hello world"
press ctrl+l
url https://example.com
point 120,220 #38bdf8 id p1 : Target button
circle 300,400,35 #10b981 id c1
confirm 5000 700,520 Confirm sending email
done Finished
`
	cmds, err := ParseBatch(input)
	if err != nil {
		t.Fatalf("ParseBatch() error = %v", err)
	}
	if len(cmds) != 13 {
		t.Fatalf("got %d commands, want 13", len(cmds))
	}
	if cmds[1].Kind != CmdClickElement || cmds[1].ElementID != 4 {
		t.Fatalf("unexpected cmd[1]: %+v", cmds[1])
	}
	if cmds[3].Button != "right" || cmds[3].Count != 2 || !cmds[3].Sensitive {
		t.Fatalf("unexpected click cmd: %+v", cmds[3])
	}
	if cmds[6].Text != "hello world" {
		t.Fatalf("unexpected type text: %q", cmds[6].Text)
	}
	if cmds[9].OverlayID != "p1" || cmds[9].Text != "Target button" {
		t.Fatalf("unexpected point cmd: %+v", cmds[9])
	}
	if cmds[11].Duration != 5000 || !cmds[11].Sensitive {
		t.Fatalf("unexpected confirm cmd: %+v", cmds[11])
	}
}

func TestParseOutOfRangeReject(t *testing.T) {
	if _, err := ParseLine("click 1200,500"); err == nil {
		t.Fatal("expected error for coordinate > 1000")
	}
	if _, err := ParseLine("unknown_verb 1,2"); err == nil {
		t.Fatal("expected error for unknown verb")
	}
}

func TestParseResilientLLMFormatting(t *testing.T) {
	cases := []string{
		"- `click (500, 300)`",
		"1. wait 1s",
		"2. point (120, 220) #38bdf8 : Button",
	}
	for _, raw := range cases {
		cmd, err := ParseLine(raw)
		if err != nil {
			t.Fatalf("ParseLine(%q) unexpected error: %v", raw, err)
		}
		if cmd.Kind == CmdWait && cmd.Duration != 1000 {
			t.Fatalf("wait 1s = %d ms, want 1000", cmd.Duration)
		}
	}
}

func TestParseLineUnwrapsDeepSeekToolMarkup(t *testing.T) {
	// Lines as DeepSeek V4.1 streams them when it falls back to its native
	// tool-call format instead of plain Actilo commands.
	for _, line := range []string{"<｜DSML｜ calls>", "</｜DSML｜ invoke>", "</｜DSML｜ calls>", "<|tool_call_end|>"} {
		if _, err := ParseLine(line); !errors.Is(err, ErrIgnorable) {
			t.Errorf("%q: want ErrIgnorable, got %v", line, err)
		}
	}
	cmd, err := ParseLine(`<｜DSML｜ invoke name="rect 416,140 608,186 cyan : Calculator display</｜DSML｜ parameter>`)
	if err != nil {
		t.Fatal(err)
	}
	if cmd.Kind != CmdRect || cmd.X != 416 || cmd.Y2 != 186 || cmd.Text != "Calculator display" {
		t.Fatalf("got %+v", cmd)
	}
	cmd, err = ParseLine(`<｜DSML｜ parameter name="command" string="true">click 500,300</｜DSML｜ parameter>`)
	if err != nil || cmd.Kind != CmdClick || cmd.X != 500 {
		t.Fatalf("parameter body: %+v %v", cmd, err)
	}
	// Plain commands are untouched, including text that mentions tags.
	cmd, err = ParseLine(`type use <b>bold</b> here`)
	if err != nil || cmd.Kind != CmdType || cmd.Text != "use <b>bold</b> here" {
		t.Fatalf("plain type: %+v %v", cmd, err)
	}
}

func TestZoomAskAndFileCommands(t *testing.T) {
	for line, check := range map[string]func(Command) bool{
		"zoom 100,200 400,300":       func(c Command) bool { return c.X == 100 && c.Y == 200 && c.X2 == 400 && c.Y2 == 300 },
		"zoom (100, 200) (400, 300)": func(c Command) bool { return c.X == 100 && c.Y2 == 300 },
		"ask Which file (the new one, or the old one)? | New | Old": func(c Command) bool {
			return c.Text == "Which file (the new one, or the old one)?" && len(c.Options) == 2 && c.Options[1] == "Old"
		},
		"ask What is the title?": func(c Command) bool { return c.Text == "What is the title?" && c.Options == nil },
		// What the user approves must be what runs, character by character.
		"run Get-ChildItem (Join-Path $HOME 'a, b') | Select Name": func(c Command) bool {
			return c.Text == "Get-ChildItem (Join-Path $HOME 'a, b') | Select Name" && c.Raw == "run "+c.Text
		},
		"run echo `date`":              func(c Command) bool { return c.Text == "echo `date`" },
		"`run ls -la`":                 func(c Command) bool { return c.Text == "ls -la" },
		`read "C:\My files\a (1).txt"`: func(c Command) bool { return c.Path == `C:\My files\a (1).txt` },
		`write notes.txt | one\ntwo | three \\n`: func(c Command) bool {
			return c.Path == "notes.txt" && c.Text == "one\ntwo | three \\n"
		},
		"write empty.txt |": func(c Command) bool { return c.Path == "empty.txt" && c.Text == "" },
	} {
		c, err := ParseLine(line)
		if err != nil || !check(c) {
			t.Errorf("%s: %+v %v", line, c, err)
		}
	}
	for _, bad := range []string{"zoom 100,200", "zoom 1,2 3000,4", "ask", "ask | Yes", "run", "read", "write a.txt", "write | text"} {
		if c, err := ParseLine(bad); err == nil {
			t.Errorf("%q was accepted: %+v", bad, c)
		}
	}
}

func TestDragThroughManyPoints(t *testing.T) {
	c, err := ParseLine("drag 100,100 200,150 (300, 100) 400,50")
	if err != nil || c.X2 != 200 || len(c.More) != 2 || c.More[1] != [2]int{400, 50} {
		t.Fatalf("%+v %v", c, err)
	}
	if c, err := ParseLine("drag 1,1 2,2"); err != nil || c.More != nil {
		t.Fatalf("%+v %v", c, err)
	}
	for _, bad := range []string{"drag 1,1 2,2 right", "drag 1,1 2,2 3,3000", "drag" + strings.Repeat(" 5,5", maxStroke+1)} {
		if _, err := ParseLine(bad); err == nil {
			t.Errorf("%.30q was accepted", bad)
		}
	}
}
