package cli

import (
	"bytes"
	"context"
	"io"
	"testing"
)

func TestDispatchPrependsDefaultForFlagArgs(t *testing.T) {
	var gotName string
	var gotArgs []string
	app := &App{Name: "tool", Default: "serve", Commands: []Command{
		{Name: "serve", Run: func(_ context.Context, args []string, _, _ io.Writer) int {
			gotName, gotArgs = "serve", args
			return ExitOK
		}},
	}}
	var out, errBuf bytes.Buffer
	if code := Dispatch(app, []string{"-env", "dev"}, &out, &errBuf); code != ExitOK {
		t.Fatalf("code = %d, want %d", code, ExitOK)
	}
	if gotName != "serve" || len(gotArgs) != 2 || gotArgs[0] != "-env" || gotArgs[1] != "dev" {
		t.Fatalf("dispatch = %q %v", gotName, gotArgs)
	}
}

func TestDispatchKeepsExplicitSubcommand(t *testing.T) {
	var gotName string
	app := &App{Name: "tool", Default: "serve", Commands: []Command{
		{Name: "serve", Run: func(context.Context, []string, io.Writer, io.Writer) int { gotName = "serve"; return ExitOK }},
		{Name: "doctor", Run: func(context.Context, []string, io.Writer, io.Writer) int { gotName = "doctor"; return ExitOK }},
	}}
	var out, errBuf bytes.Buffer
	if code := Dispatch(app, []string{"doctor"}, &out, &errBuf); code != ExitOK || gotName != "doctor" {
		t.Fatalf("code=%d name=%q", code, gotName)
	}
}

func TestParseFlagsWithHelp(t *testing.T) {
	fs := NewFlagSet("serve", io.Discard)
	fs.Bool("env", false, "environment")
	rest, code, help := ParseFlagsWithHelp(fs, []string{"-h"})
	if code != ExitOK || !help || len(rest) != 0 {
		t.Fatalf("help parse = rest=%v code=%d help=%v", rest, code, help)
	}
	fs2 := NewFlagSet("serve", io.Discard)
	fs2.Bool("env", false, "environment")
	rest, code, help = ParseFlagsWithHelp(fs2, []string{"-env"})
	if code != ExitOK || help || len(rest) != 0 {
		t.Fatalf("normal parse = rest=%v code=%d help=%v", rest, code, help)
	}
}
