package winps

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"testing"
)

// With pwsh installed (or named by WMI_PWSH) the scripts run for real,
// against stand-ins for what only Windows has.
func useShell(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the scripts would change this computer")
	}
	p := os.Getenv("WMI_PWSH")
	if p == "" {
		var err error
		if p, err = exec.LookPath("pwsh"); err != nil {
			t.Skip("pwsh is not installed")
		}
	}
	old := Shell
	Shell = p
	t.Cleanup(func() { Shell = old })
}

func TestScriptsAreASCII(t *testing.T) {
	list, _ := files.ReadDir("scripts")
	for _, f := range list {
		raw, _ := files.ReadFile("scripts/" + f.Name())
		for i, b := range raw {
			if b > 126 || b == '\r' {
				t.Fatalf("%s has byte %#x at %d: PowerShell 5.1 reads scripts by the computer's language", f.Name(), b, i)
			}
		}
	}
}

func TestScriptsParse(t *testing.T) {
	useShell(t)
	list, _ := files.ReadDir("scripts")
	for _, f := range list {
		name := strings.TrimSuffix(f.Name(), ".ps1")
		if name == "common" {
			continue
		}
		text, err := Script(name)
		if err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command(Shell, "-NoProfile", "-Command", "$e=$null;$null=[Management.Automation.Language.Parser]::ParseInput([Console]::In.ReadToEnd(),[ref]$null,[ref]$e);$e|ForEach-Object{$_.ToString()};exit $e.Count")
		cmd.Stdin = strings.NewReader(text)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Errorf("%s: %s", name, out)
		}
	}
}

func TestArgumentsAreData(t *testing.T) {
	useShell(t)
	want := "a'; $(throw 'x') `n \"é漢😀\"\nend"
	var got struct{ Text string }
	if err := Run(context.Background(), "echo", map[string]string{"text": want}, &got); err != nil {
		t.Fatal(err)
	}
	if got.Text != want {
		t.Fatalf("%q", got.Text)
	}
	var said []string
	err := Stream(context.Background(), "echo", map[string]string{"fail": "Nein, schön", "say": "working"}, func(s string) { said = append(said, s) }, nil)
	var e *Error
	if !errors.As(err, &e) || e.Message != "Nein, schön" || len(said) != 1 || said[0] != "working" {
		t.Fatalf("%v %q", err, said)
	}
}
