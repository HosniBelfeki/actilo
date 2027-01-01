// Package dsl implements the compact, streaming-friendly desktop action DSL
// used by Actilo multimodal providers and MCP clients.
//
// Coordinates are normalized on a 0..1000 virtual grid so models remain
// independent of physical monitor DPI and resolution.
package dsl

import (
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// Kind identifies an atomic desktop, overlay, or control-flow command.
type Kind string

const (
	CmdClick        Kind = "click"
	CmdDoubleClick  Kind = "doubleclick"
	CmdRightClick   Kind = "rightclick"
	CmdClickElement Kind = "click_element"
	CmdMove         Kind = "move"
	CmdDrag         Kind = "drag"
	CmdScroll       Kind = "scroll"
	CmdType         Kind = "type"
	CmdPress        Kind = "press"
	CmdHold         Kind = "hold"
	CmdRelease      Kind = "release"
	CmdOpen         Kind = "open"
	CmdURL          Kind = "url"
	CmdWait         Kind = "wait"
	CmdPoint        Kind = "point"
	CmdRect         Kind = "rect"
	CmdCircle       Kind = "circle"
	CmdArrow        Kind = "arrow"
	CmdLabel        Kind = "label"
	CmdClear        Kind = "clear"
	CmdSay          Kind = "say"
	CmdConfirm      Kind = "confirm"
	CmdDone         Kind = "done"
	CmdQuit         Kind = "quit"  // close Actilo itself
	CmdZoom         Kind = "zoom"  // look at a part of the screen in full detail
	CmdAsk          Kind = "ask"   // ask the user and wait for the answer
	CmdRun          Kind = "run"   // run one command line, always after approval
	CmdRead         Kind = "read"  // read a text file, always after approval
	CmdWrite        Kind = "write" // write a text file, always after approval
)

// Command is a single parsed instruction from the action DSL.
type Command struct {
	Raw       string `json:"raw"`
	Kind      Kind   `json:"kind"`
	X         int    `json:"x,omitempty"`
	Y         int    `json:"y,omitempty"`
	X2        int    `json:"x2,omitempty"`
	Y2        int    `json:"y2,omitempty"`
	Radius    int    `json:"radius,omitempty"`
	DeltaX    int    `json:"delta_x,omitempty"`
	DeltaY    int    `json:"delta_y,omitempty"`
	Relative  bool   `json:"relative,omitempty"`
	Button    string `json:"button,omitempty"`
	Count     int    `json:"count,omitempty"`
	Direction string `json:"direction,omitempty"`
	Text      string `json:"text,omitempty"`
	Keys      string `json:"keys,omitempty"`
	ElementID int    `json:"element_id,omitempty"`
	Speed     string `json:"speed,omitempty"`
	Duration  int    `json:"duration_ms,omitempty"`
	Color     string `json:"color,omitempty"`
	OverlayID string `json:"overlay_id,omitempty"`
	Sensitive bool   `json:"sensitive,omitempty"`

	More    [][2]int `json:"more,omitempty"`    // drag: the points after the second one
	Options []string `json:"options,omitempty"` // ask: answers to pick from
	Path    string   `json:"path,omitempty"`    // read, write: the file
}

// WaitsForResult reports whether the model has to see what came out of the
// command before it can go on.
func (k Kind) WaitsForResult() bool {
	return k == CmdZoom || k == CmdAsk || k == CmdRun || k == CmdRead
}

// ParseBatch parses a multi-line DSL block into ordered Commands.
// Empty lines and # comments are skipped.
func ParseBatch(input string) ([]Command, error) {
	lines := strings.Split(input, "\n")
	cmds := make([]Command, 0, len(lines))
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") || strings.HasPrefix(trimmed, "//") || strings.HasPrefix(trimmed, "```") {
			continue
		}
		cmd, err := ParseLine(trimmed)
		if err != nil {
			return nil, fmt.Errorf("line %d (%q): %w", i+1, trimmed, err)
		}
		cmds = append(cmds, cmd)
	}
	return cmds, nil
}

// ParseLine parses a single DSL command line, tolerating common LLM formatting
// artifacts (bullet prefixes, inline backticks, spaced coordinates, ms/s units).
func ParseLine(line string) (Command, error) {
	unwrapped, ok := unwrapToolMarkup(strings.TrimSpace(line))
	if !ok {
		return Command{}, ErrIgnorable
	}
	trimmed := cleanLLMFormatting(unwrapped)
	if trimmed == "" {
		return Command{}, fmt.Errorf("empty command")
	}

	// Preserve raw payload after the verb for free-text commands.
	verb, rest, _ := strings.Cut(trimmed, " ")
	verb = strings.ToLower(strings.TrimSpace(verb))
	rest = strings.TrimSpace(rest)

	cmd := Command{
		Raw:  trimmed,
		Kind: Kind(verb),
	}

	switch cmd.Kind {
	case CmdClick, CmdDoubleClick, CmdRightClick:
		return parseClick(cmd, rest)
	case CmdClickElement:
		id, err := strconv.Atoi(rest)
		if err != nil || id <= 0 {
			return cmd, fmt.Errorf("click_element requires positive element id, got %q", rest)
		}
		cmd.ElementID = id
		return cmd, nil
	case CmdMove:
		return parseMove(cmd, rest)
	case CmdDrag:
		return parseDrag(cmd, rest)
	case CmdScroll:
		return parseScroll(cmd, rest)
	case CmdType:
		if rest == "" {
			return cmd, fmt.Errorf("type requires text")
		}
		cmd.Text = unquoteIfWrapped(rest)
		return cmd, nil
	case CmdPress, CmdHold:
		if rest == "" {
			return cmd, fmt.Errorf("%s requires key or chord", verb)
		}
		fields := strings.Fields(rest)
		cmd.Keys = fields[0]
		cmd.Count = 1
		if len(fields) > 1 {
			if n, err := strconv.Atoi(fields[1]); err == nil && n > 0 {
				cmd.Count = n
			}
		}
		return cmd, nil
	case CmdRelease:
		cmd.Keys = rest
		return cmd, nil
	case CmdOpen, CmdURL:
		if rest == "" {
			return cmd, fmt.Errorf("%s requires target", verb)
		}
		cmd.Text = unquoteIfWrapped(rest)
		return cmd, nil
	case CmdWait:
		ms := 500
		if rest != "" {
			tok := strings.ToLower(strings.Fields(rest)[0])
			mul := 1
			if strings.HasSuffix(tok, "ms") {
				tok = strings.TrimSuffix(tok, "ms")
			} else if strings.HasSuffix(tok, "s") {
				tok = strings.TrimSuffix(tok, "s")
				mul = 1000
			}
			n, err := strconv.Atoi(tok)
			if err != nil || n < 0 {
				return cmd, fmt.Errorf("wait requires non-negative milliseconds, got %q", rest)
			}
			ms = n * mul
		}
		cmd.Duration = ms
		return cmd, nil
	case CmdPoint:
		return parsePoint(cmd, rest)
	case CmdRect, CmdArrow:
		return parseBoxOrArrow(cmd, rest)
	case CmdCircle:
		return parseCircle(cmd, rest)
	case CmdLabel:
		return parseLabel(cmd, rest)
	case CmdClear:
		cmd.OverlayID = rest
		return cmd, nil
	case CmdQuit:
		return cmd, nil
	case CmdSay, CmdDone:
		cmd.Text = unquoteIfWrapped(rest)
		return cmd, nil
	case CmdConfirm:
		return parseConfirm(cmd, rest)
	case CmdZoom:
		return parseZoom(cmd, rest)
	case CmdAsk:
		return parseAsk(cmd, rest)
	case CmdRun:
		if rest == "" {
			return cmd, fmt.Errorf("run requires a command line")
		}
		cmd.Text = rest
		return cmd, nil
	case CmdRead:
		if cmd.Path = unquoteIfWrapped(rest); cmd.Path == "" {
			return cmd, fmt.Errorf("read requires a file")
		}
		return cmd, nil
	case CmdWrite:
		path, text, ok := strings.Cut(rest, "|")
		if cmd.Path = unquoteIfWrapped(strings.TrimSpace(path)); !ok || cmd.Path == "" {
			return cmd, fmt.Errorf("write requires PATH | TEXT")
		}
		cmd.Text = unescapeText(strings.TrimPrefix(text, " "))
		return cmd, nil
	default:
		return cmd, fmt.Errorf("unknown command %q", verb)
	}
}

func parseZoom(cmd Command, rest string) (Command, error) {
	fields := strings.Fields(rest)
	if len(fields) != 2 {
		return cmd, fmt.Errorf("zoom requires X1,Y1 X2,Y2")
	}
	var ok1, ok2 bool
	cmd.X, cmd.Y, ok1 = parseCoordPair(fields[0])
	cmd.X2, cmd.Y2, ok2 = parseCoordPair(fields[1])
	if !ok1 || !ok2 {
		return cmd, fmt.Errorf("invalid zoom coordinates %q", rest)
	}
	return cmd, nil
}

// maxOptions is how many answers a question can offer as buttons.
const maxOptions = 4

func parseAsk(cmd Command, rest string) (Command, error) {
	parts := strings.Split(rest, "|")
	cmd.Text = unquoteIfWrapped(strings.TrimSpace(parts[0]))
	if cmd.Text == "" {
		return cmd, fmt.Errorf("ask requires a question")
	}
	for _, p := range parts[1:] {
		if p = strings.TrimSpace(p); p != "" && len(cmd.Options) < maxOptions {
			cmd.Options = append(cmd.Options, p)
		}
	}
	return cmd, nil
}

// unescapeText turns \n, \t and \\ into the characters they stand for: a
// command is one line, and the text of a file has many.
func unescapeText(s string) string {
	return strings.NewReplacer(`\\`, `\`, `\n`, "\n", `\t`, "\t").Replace(s)
}

func parseClick(cmd Command, rest string) (Command, error) {
	cmd.Button = "left"
	cmd.Count = 1
	if cmd.Kind == CmdDoubleClick {
		cmd.Count = 2
	} else if cmd.Kind == CmdRightClick {
		cmd.Button = "right"
	}

	fields := strings.Fields(rest)
	for _, f := range fields {
		if x, y, ok := parseCoordPair(f); ok {
			cmd.X, cmd.Y = x, y
			continue
		}
		lower := strings.ToLower(f)
		switch lower {
		case "left", "right", "middle":
			cmd.Button = lower
		case "sensitive", "!sensitive":
			cmd.Sensitive = true
		default:
			if n, err := strconv.Atoi(f); err == nil && n > 0 && n <= 5 {
				cmd.Count = n
			} else {
				return cmd, fmt.Errorf("unexpected click token %q", f)
			}
		}
	}
	return cmd, nil
}

func parseMove(cmd Command, rest string) (Command, error) {
	fields := strings.Fields(rest)
	if len(fields) == 0 {
		return cmd, fmt.Errorf("move requires coordinates")
	}
	if strings.HasPrefix(fields[0], "+") || strings.HasPrefix(fields[0], "-") {
		dx, dy, ok := parseSignedPair(fields[0])
		if !ok {
			return cmd, fmt.Errorf("invalid relative move %q", fields[0])
		}
		cmd.Relative = true
		cmd.DeltaX = dx
		cmd.DeltaY = dy
	} else {
		x, y, ok := parseCoordPair(fields[0])
		if !ok {
			return cmd, fmt.Errorf("invalid coordinates %q", fields[0])
		}
		cmd.X, cmd.Y = x, y
	}
	if len(fields) > 1 {
		cmd.Speed = strings.ToLower(fields[1])
	}
	return cmd, nil
}

// maxStroke is how many points one drag can go through.
const maxStroke = 200

func parseDrag(cmd Command, rest string) (Command, error) {
	fields := strings.Fields(rest)
	if len(fields) < 2 {
		return cmd, fmt.Errorf("drag requires X1,Y1 X2,Y2")
	}
	x1, y1, ok1 := parseCoordPair(fields[0])
	x2, y2, ok2 := parseCoordPair(fields[1])
	if !ok1 || !ok2 {
		return cmd, fmt.Errorf("invalid drag coordinates %q", rest)
	}
	cmd.X, cmd.Y, cmd.X2, cmd.Y2 = x1, y1, x2, y2
	cmd.Button = "left"
	if len(fields) > maxStroke {
		return cmd, fmt.Errorf("drag takes at most %d points", maxStroke)
	}
	for _, f := range fields[2:] {
		x, y, ok := parseCoordPair(f)
		if !ok {
			return cmd, fmt.Errorf("invalid drag coordinates %q", f)
		}
		cmd.More = append(cmd.More, [2]int{x, y})
	}
	return cmd, nil
}

func parseScroll(cmd Command, rest string) (Command, error) {
	fields := strings.Fields(rest)
	if len(fields) == 0 {
		return cmd, fmt.Errorf("scroll requires direction or delta")
	}
	cmd.Direction = "down"
	cmd.Count = 3
	for _, f := range fields {
		if x, y, ok := parseCoordPair(f); ok {
			cmd.X, cmd.Y = x, y
			continue
		}
		lower := strings.ToLower(f)
		switch lower {
		case "up", "down", "left", "right":
			cmd.Direction = lower
		default:
			if n, err := strconv.Atoi(f); err == nil && n > 0 {
				cmd.Count = n
			} else {
				return cmd, fmt.Errorf("unexpected scroll token %q", f)
			}
		}
	}
	return cmd, nil
}

func parsePoint(cmd Command, rest string) (Command, error) {
	coord, labelPart, hasColon := strings.Cut(rest, ":")
	fields := strings.Fields(coord)
	if len(fields) == 0 {
		return cmd, fmt.Errorf("point requires X,Y")
	}
	x, y, ok := parseCoordPair(fields[0])
	if !ok {
		return cmd, fmt.Errorf("invalid point coordinates %q", fields[0])
	}
	cmd.X, cmd.Y = x, y
	for i := 1; i < len(fields); i++ {
		if strings.EqualFold(fields[i], "id") && i+1 < len(fields) {
			cmd.OverlayID = fields[i+1]
			i++
		} else if cmd.Color == "" {
			cmd.Color = fields[i]
		}
	}
	if hasColon {
		cmd.Text = strings.TrimSpace(labelPart)
	}
	return cmd, nil
}

func parseBoxOrArrow(cmd Command, rest string) (Command, error) {
	head, labelPart, hasColon := strings.Cut(rest, ":")
	fields := strings.Fields(head)
	if len(fields) < 2 {
		return cmd, fmt.Errorf("%s requires X1,Y1 X2,Y2", cmd.Kind)
	}
	x1, y1, ok1 := parseCoordPair(fields[0])
	x2, y2, ok2 := parseCoordPair(fields[1])
	if !ok1 || !ok2 {
		return cmd, fmt.Errorf("invalid coordinates in %q", head)
	}
	cmd.X, cmd.Y, cmd.X2, cmd.Y2 = x1, y1, x2, y2
	for i := 2; i < len(fields); i++ {
		if strings.EqualFold(fields[i], "id") && i+1 < len(fields) {
			cmd.OverlayID = fields[i+1]
			i++
		} else if cmd.Color == "" {
			cmd.Color = fields[i]
		}
	}
	if hasColon {
		cmd.Text = strings.TrimSpace(labelPart)
	}
	return cmd, nil
}

func parseCircle(cmd Command, rest string) (Command, error) {
	fields := strings.Fields(rest)
	if len(fields) == 0 {
		return cmd, fmt.Errorf("circle requires X,Y,R")
	}
	parts := strings.Split(fields[0], ",")
	if len(parts) != 3 {
		return cmd, fmt.Errorf("circle requires X,Y,R, got %q", fields[0])
	}
	x, err1 := parseNormalizedCoord(parts[0])
	y, err2 := parseNormalizedCoord(parts[1])
	r, err3 := strconv.Atoi(strings.TrimSpace(parts[2]))
	if err1 != nil || err2 != nil || err3 != nil || r <= 0 {
		return cmd, fmt.Errorf("invalid circle %q", fields[0])
	}
	cmd.X, cmd.Y, cmd.Radius = x, y, r
	for i := 1; i < len(fields); i++ {
		if strings.EqualFold(fields[i], "id") && i+1 < len(fields) {
			cmd.OverlayID = fields[i+1]
			i++
		} else if cmd.Color == "" {
			cmd.Color = fields[i]
		}
	}
	return cmd, nil
}

func parseLabel(cmd Command, rest string) (Command, error) {
	head, text, hasColon := strings.Cut(rest, ":")
	if !hasColon {
		return cmd, fmt.Errorf("label requires `X,Y [COLOR] : TEXT`")
	}
	fields := strings.Fields(head)
	if len(fields) == 0 {
		return cmd, fmt.Errorf("label requires coordinates")
	}
	x, y, ok := parseCoordPair(fields[0])
	if !ok {
		return cmd, fmt.Errorf("invalid label coordinates %q", fields[0])
	}
	cmd.X, cmd.Y = x, y
	if len(fields) > 1 {
		cmd.Color = fields[1]
	}
	cmd.Text = strings.TrimSpace(text)
	return cmd, nil
}

func parseConfirm(cmd Command, rest string) (Command, error) {
	fields := strings.Fields(rest)
	if len(fields) < 2 {
		return cmd, fmt.Errorf("confirm requires `MS [X,Y] TEXT`")
	}
	ms, err := strconv.Atoi(fields[0])
	if err != nil || ms <= 0 {
		return cmd, fmt.Errorf("confirm requires positive timeout ms, got %q", fields[0])
	}
	cmd.Duration = ms
	idx := 1
	if x, y, ok := parseCoordPair(fields[1]); ok {
		cmd.X, cmd.Y = x, y
		idx = 2
	}
	if idx < len(fields) {
		cmd.Text = strings.Join(fields[idx:], " ")
	}
	cmd.Sensitive = true
	return cmd, nil
}

func parseCoordPair(token string) (int, int, bool) {
	parts := strings.Split(token, ",")
	if len(parts) != 2 {
		return 0, 0, false
	}
	x, err1 := parseNormalizedCoord(parts[0])
	y, err2 := parseNormalizedCoord(parts[1])
	if err1 != nil || err2 != nil {
		return 0, 0, false
	}
	return x, y, true
}

func parseSignedPair(token string) (int, int, bool) {
	parts := strings.Split(token, ",")
	if len(parts) != 2 {
		return 0, 0, false
	}
	dx, err1 := strconv.Atoi(strings.TrimSpace(parts[0]))
	dy, err2 := strconv.Atoi(strings.TrimSpace(parts[1]))
	if err1 != nil || err2 != nil {
		return 0, 0, false
	}
	return dx, dy, true
}

func parseNormalizedCoord(s string) (int, error) {
	v, err := strconv.Atoi(strings.TrimSpace(s))
	if err != nil {
		return 0, err
	}
	if v < 0 || v > 1000 {
		return 0, fmt.Errorf("coordinate %d out of 0..1000 range", v)
	}
	return v, nil
}

func unquoteIfWrapped(s string) string {
	if len(s) >= 2 {
		if (s[0] == '"' && s[len(s)-1] == '"') || (s[0] == '\'' && s[len(s)-1] == '\'') {
			return s[1 : len(s)-1]
		}
	}
	return s
}

// carriesText lists the commands whose words must arrive exactly as written.
var carriesText = map[string]bool{
	"type": true, "say": true, "done": true, "ask": true, "run": true, "read": true, "write": true,
}

func cleanLLMFormatting(s string) string {
	s = strings.TrimSpace(s)
	for _, prefix := range []string{"- ", "* ", "• "} {
		s = strings.TrimPrefix(s, prefix)
	}
	// Strip numbered list prefix like "1. "
	if dot := strings.Index(s, ". "); dot > 0 && dot <= 3 {
		if _, err := strconv.Atoi(s[:dot]); err == nil {
			s = strings.TrimSpace(s[dot+2:])
		}
	}
	s = strings.TrimSpace(s)
	if verb, _, _ := strings.Cut(s, " "); !carriesText[strings.ToLower(verb)] || strings.HasPrefix(s, "`") {
		s = strings.TrimSpace(strings.Trim(s, "`"))
	}
	// Normalize "(X, Y)" -> "X,Y" for coordinate pairs without touching text.
	if verb, _, _ := strings.Cut(s, " "); !carriesText[strings.ToLower(verb)] {
		s = strings.ReplaceAll(s, ", ", ",")
		s = strings.ReplaceAll(s, "(", "")
		s = strings.ReplaceAll(s, ")", "")
	}
	return strings.TrimSpace(s)
}

// gluedRe finds a word that follows the end of a sentence without a space.
var gluedRe = regexp.MustCompile(`[.!?…]([a-z_]+)\s`)

// SplitGlued separates a command from the sentence in front of it. Some models
// send both as two parts of a reply, and the line break between them is lost:
// "say I will look.open Calculator".
func SplitGlued(line string) []string {
	trimmed := strings.TrimSpace(line)
	if len(trimmed) < 4 || !strings.EqualFold(trimmed[:4], "say ") {
		return []string{line}
	}
	for _, m := range gluedRe.FindAllStringSubmatchIndex(trimmed, -1) {
		switch Kind(trimmed[m[2]:m[3]]) {
		case CmdOpen, CmdURL, CmdClick, CmdDoubleClick, CmdRightClick, CmdClickElement, CmdMove, CmdDrag,
			CmdScroll, CmdType, CmdPress, CmdWait, CmdZoom, CmdAsk, CmdDone:
			if _, err := ParseLine(trimmed[m[2]:]); err == nil {
				return []string{trimmed[:m[2]], trimmed[m[2]:]}
			}
		}
	}
	return []string{line}
}

// ErrIgnorable marks a line that is only a model's tool-call wrapper (for
// example DeepSeek's "<｜DSML｜ calls>"): not a command, and not a mistake.
var ErrIgnorable = errors.New("tool-call markup, not a command")

// toolTagRe matches one tool-call tag: <｜DSML｜ ...>, <|tool_call|>, <tool_call>,
// and their closing forms. Fullwidth and ASCII bars both occur.
var toolTagRe = regexp.MustCompile(`(?i)</?\s*(?:[｜|][^｜|>]*[｜|]\s*)?(?:dsml|tool[_▁ ]?calls?|tool[_▁ ]?call[_▁ ]?(?:begin|end)|function[_ ]?calls?|invoke|parameter|calls)[^>]*>|<\s*[｜|][^>]*?(?:tool|dsml|function)[^>]*[｜|]\s*>`)

// invokeNameRe reads the command some models put in invoke name="...".
var invokeNameRe = regexp.MustCompile(`(?i)\bname\s*=\s*"([^"<]+)`)

// unwrapToolMarkup turns a line wrapped in a model's native tool-call markup
// back into the plain Actilo command it carries. ok is false when the line
// held markup only.
func unwrapToolMarkup(s string) (string, bool) {
	if !strings.Contains(s, "<") || !toolTagRe.MatchString(s) {
		return s, true
	}
	if m := invokeNameRe.FindStringSubmatch(s); m != nil {
		inner := strings.TrimSpace(m[1])
		// name="invoke" style wrappers name a tool, not a command: fall through
		// to the parameter text in that case.
		if strings.ContainsAny(inner, " ,:") {
			return inner, true
		}
	}
	rest := strings.TrimSpace(toolTagRe.ReplaceAllString(s, " "))
	rest = strings.Trim(rest, `"' `)
	if rest == "" {
		return "", false
	}
	return rest, true
}
