package cli

import (
	"context"
	"errors"
	"flag"
	"io"
)

// Dispatch runs app with a compatibility fallback for CLIs whose primary
// command is intentionally unnamed. When args is non-empty and args[0] is not
// a declared subcommand or alias, Default is prepended before delegating to
// App.Run. This makes "tool -env dev" and "tool dev" equivalent to
// "tool <default> -env dev" and "tool <default> dev".
func Dispatch(app *App, args []string, stdout, stderr io.Writer) int {
	return app.Run(context.Background(), normalizeArgs(app, args), stdout, stderr)
}

func normalizeArgs(app *App, args []string) []string {
	if app == nil || len(args) == 0 || app.Default == "" {
		return args
	}
	if matchesCommand(app, args[0]) {
		return args
	}
	return append([]string{app.Default}, args...)
}

func matchesCommand(app *App, name string) bool {
	for i := range app.Commands {
		if app.Commands[i].Name == name {
			return true
		}
	}
	for i := range app.Commands {
		for _, alias := range app.Commands[i].Aliases {
			if alias == name {
				return true
			}
		}
	}
	return false
}

// ParseFlagsWithHelp behaves like ParseFlags but also reports whether the
// caller only asked for help. Callers that may have side effects must return
// immediately when help is true instead of continuing with empty arguments.
func ParseFlagsWithHelp(fs *flag.FlagSet, args []string) (rest []string, code int, help bool) {
	if fs == nil {
		return nil, ExitUsage, false
	}
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return fs.Args(), ExitOK, true
		}
		return nil, ExitUsage, false
	}
	return fs.Args(), ExitOK, false
}
