// Package winps runs the agent's own PowerShell on Windows: fixed scripts
// that are part of the signed agent, which read or change what Windows
// offers only to PowerShell and COM. Nothing from Core becomes code: a
// script gets its arguments as data, over its standard input.
package winps

import (
	"bytes"
	"context"
	"embed"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"strings"
	"time"
	"unicode/utf16"
)

//go:embed scripts/*.ps1
var files embed.FS

// Shell is the PowerShell that runs the scripts; tests set their own. On
// Windows it is the one that is part of Windows, by its full path.
var Shell = shell()

// StandIns is PowerShell that tests put before a script, in place of what
// only Windows has. The agent leaves it empty.
var StandIns string

// most is how much a script may answer.
const most = 32 << 20

// start reads the arguments and the script from standard input, so neither
// shows in the list of processes. PowerShell 5.1 reads its input by the
// computer's language, so what it gets is plain ASCII.
const start = `$ErrorActionPreference='Stop';$ProgressPreference='SilentlyContinue';[Console]::OutputEncoding=New-Object Text.UTF8Encoding $false;` +
	`$in=[Console]::In;$a=$in.ReadLine()|ConvertFrom-Json;$s=[scriptblock]::Create([Text.Encoding]::UTF8.GetString([Convert]::FromBase64String($in.ReadLine())));` +
	`try{$r=@{data=(& $s $a)}}catch{$r=@{error=[string]$_.Exception.Message}};[Console]::Out.WriteLine('@@wmi@@'+(ConvertTo-Json -InputObject $r -Depth 12 -Compress))`

// Error is what a script says went wrong.
type Error struct{ Message string }

func (e *Error) Error() string { return e.Message }

// Script is one of the agent's scripts, after the functions they share.
func Script(name string) (string, error) {
	common, err := files.ReadFile("scripts/common.ps1")
	if err != nil {
		return "", err
	}
	own, err := files.ReadFile("scripts/" + name + ".ps1")
	if err != nil {
		return "", fmt.Errorf("the agent has no script %s", name)
	}
	// param() must come first in a script block.
	return strings.ReplaceAll("param($a)\n"+string(common)+"\n"+StandIns+"\n"+string(own), "\r\n", "\n"), nil
}

// Run runs a script with args and reads its answer into out.
func Run(ctx context.Context, name string, args, out any) error {
	return Stream(ctx, name, args, nil, out)
}

// Stream is Run for a script that also says how it gets on: each line it
// writes with Write-Host goes to said.
func Stream(ctx context.Context, name string, args any, said func(string), out any) error {
	if Shell == "" {
		return errors.New("This needs Windows")
	}
	if refusedHere() {
		return ErrTest
	}
	script, err := Script(name)
	if err != nil {
		return err
	}
	if args == nil {
		args = struct{}{}
	}
	input, err := json.Marshal(args)
	if err != nil {
		return err
	}
	if _, set := ctx.Deadline(); !set {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, 5*time.Minute)
		defer cancel()
	}
	cmd := exec.CommandContext(ctx, Shell, "-NoLogo", "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-EncodedCommand", encode(start))
	hide(cmd)
	cmd.WaitDelay = 5 * time.Second
	cmd.Stdin = strings.NewReader(ascii(input) + "\n" + base64.StdEncoding.EncodeToString([]byte(script)) + "\n")
	w := &lines{said: said}
	var bad capped
	cmd.Stdout, cmd.Stderr = w, &bad
	runErr := cmd.Run()
	w.end()
	if w.answer == nil {
		if ctx.Err() != nil {
			return fmt.Errorf("Windows did not answer in time: %w", ctx.Err())
		}
		if w.over {
			return errors.New("Windows answered more than the agent reads")
		}
		if text := strings.TrimSpace(bad.String()); text != "" {
			return errors.New("PowerShell stopped: " + firstLine(text))
		}
		return fmt.Errorf("PowerShell gave no answer (%v)", runErr)
	}
	var got struct {
		Data  json.RawMessage `json:"data"`
		Error *string         `json:"error"`
	}
	if err := json.Unmarshal(w.answer, &got); err != nil {
		return errors.New("PowerShell answered in a form the agent does not read")
	}
	if got.Error != nil {
		return &Error{Message: firstLine(*got.Error)}
	}
	if out == nil || len(got.Data) == 0 {
		return nil
	}
	return json.Unmarshal(got.Data, out)
}

func firstLine(s string) string {
	s, _, _ = strings.Cut(strings.TrimSpace(s), "\n")
	if s = strings.TrimSpace(s); len(s) > 500 {
		s = strings.ToValidUTF8(s[:500], "")
	}
	return s
}

// encode is PowerShell's -EncodedCommand.
func encode(s string) string {
	var b bytes.Buffer
	for _, u := range utf16.Encode([]rune(s)) {
		_ = binary.Write(&b, binary.LittleEndian, u)
	}
	return base64.StdEncoding.EncodeToString(b.Bytes())
}

// ascii writes JSON with every other character as \uXXXX.
func ascii(raw []byte) string {
	var b strings.Builder
	for _, r := range string(raw) {
		if r < 0x80 {
			b.WriteRune(r)
			continue
		}
		for _, u := range utf16.Encode([]rune{r}) {
			fmt.Fprintf(&b, `\u%04x`, u)
		}
	}
	return b.String()
}

const mark = "@@wmi@@"

// lines splits the output in the answer, which is marked, and the rest.
type lines struct {
	said   func(string)
	buf    []byte
	total  int
	over   bool
	answer []byte
}

func (l *lines) Write(p []byte) (int, error) {
	n := len(p)
	if l.total += n; l.total > most {
		l.over = true
		return 0, io.ErrShortWrite
	}
	l.buf = append(l.buf, p...)
	for {
		i := bytes.IndexByte(l.buf, '\n')
		if i < 0 {
			return n, nil
		}
		l.line(l.buf[:i])
		l.buf = l.buf[i+1:]
	}
}

func (l *lines) line(b []byte) {
	b = bytes.TrimPrefix(bytes.TrimRight(b, "\r"), []byte("\xef\xbb\xbf"))
	if rest, ok := bytes.CutPrefix(b, []byte(mark)); ok {
		l.answer = bytes.Clone(rest)
	} else if l.said != nil && len(bytes.TrimSpace(b)) > 0 {
		l.said(string(bytes.ToValidUTF8(b, nil)))
	}
}

func (l *lines) end() {
	if len(l.buf) > 0 {
		l.line(l.buf)
		l.buf = nil
	}
}

// capped keeps the start of what a program says went wrong.
type capped struct{ bytes.Buffer }

func (c *capped) Write(p []byte) (int, error) {
	if room := 8192 - c.Len(); room > 0 {
		c.Buffer.Write(p[:min(room, len(p))])
	}
	return len(p), nil
}
