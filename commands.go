package gails

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"os"
	"os/signal"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"text/tabwriter"
)

// Command is a subcommand of the application binary, such as "routes" or,
// from later packages, "db:migrate". Commands run inside the app binary
// because they need the app's compiled code.
type Command struct {
	Name    string
	Summary string
	Run     func(ctx context.Context, args []string) error
}

// ErrUsage marks command-line usage errors.
var ErrUsage = errors.New("usage error")

// AddCommands registers commands. Names must be unique and must not shadow
// the built-in "server", "routes" or "help".
func (a *App) AddCommands(cmds ...Command) {
	for _, c := range cmds {
		if c.Name == "" || c.Run == nil {
			panic("gails: a command needs a Name and Run")
		}
		if a.builtin(c.Name) != nil || a.findCommand(c.Name) != nil {
			panic(fmt.Sprintf("gails: command %q is already defined", c.Name))
		}
		a.commands = append(a.commands, c)
	}
}

func (a *App) findCommand(name string) *Command {
	for i := range a.commands {
		if a.commands[i].Name == name {
			return &a.commands[i]
		}
	}
	return nil
}

func (a *App) builtin(name string) *Command {
	switch name {
	case "server", "s":
		return &Command{Name: "server", Summary: "Start the HTTP server (default)", Run: a.serverCommand}
	case "routes":
		return &Command{Name: "routes", Summary: "List routes (-grep filter, -json)", Run: a.routesCommand}
	case "help", "-h", "-help", "--help":
		return &Command{Name: "help", Summary: "Show this help", Run: func(context.Context, []string) error { a.usage(a.stdout); return nil }}
	}
	return nil
}

// Run runs the command named by os.Args, "server" by default. SIGINT and
// SIGTERM trigger a graceful shutdown.
func (a *App) Run() error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return a.RunArgs(ctx, os.Args[1:])
}

// RunArgs runs the command named by args[0] with the remaining arguments.
func (a *App) RunArgs(ctx context.Context, args []string) error {
	name := "server"
	if len(args) > 0 {
		name, args = args[0], args[1:]
	}
	cmd := a.builtin(name)
	if cmd == nil {
		cmd = a.findCommand(name)
	}
	if cmd == nil {
		return fmt.Errorf("%w: unknown command %q (run with \"help\" to list commands)", ErrUsage, name)
	}
	return cmd.Run(ctx, args)
}

func (a *App) usage(w io.Writer) {
	fmt.Fprintf(w, "Usage: %s <command> [flags]\n\nCommands:\n", a.cfg.AppName)
	tw := tabwriter.NewWriter(w, 0, 4, 2, ' ', 0)
	for _, n := range []string{"server", "routes", "help"} {
		c := a.builtin(n)
		fmt.Fprintf(tw, "  %s\t%s\n", c.Name, c.Summary)
	}
	cmds := append([]Command(nil), a.commands...)
	sort.Slice(cmds, func(i, j int) bool { return cmds[i].Name < cmds[j].Name })
	for _, c := range cmds {
		fmt.Fprintf(tw, "  %s\t%s\n", c.Name, c.Summary)
	}
	_ = tw.Flush()
}

func (a *App) serverCommand(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("server", flag.ContinueOnError)
	port := fs.Int("p", a.cfg.Server.Port, "port to listen on")
	host := fs.String("b", a.cfg.Server.Host, "address to bind to")
	if err := fs.Parse(args); err != nil {
		return fmt.Errorf("%w: %v", ErrUsage, err)
	}
	ln, err := net.Listen("tcp", net.JoinHostPort(*host, strconv.Itoa(*port)))
	if err != nil {
		return err
	}
	return a.Serve(ctx, ln)
}

func (a *App) routesCommand(_ context.Context, args []string) error {
	fs := flag.NewFlagSet("routes", flag.ContinueOnError)
	grep := fs.String("grep", "", "only show routes whose name, path or handler contains this")
	asJSON := fs.Bool("json", false, "print JSON")
	if err := fs.Parse(args); err != nil {
		return fmt.Errorf("%w: %v", ErrUsage, err)
	}
	a.Handler() // freeze so the listing matches what will be served
	var rows []RouteInfo
	for _, r := range a.Routes() {
		if *grep == "" || strings.Contains(r.Name+" "+r.Pattern+" "+r.Handler, *grep) {
			rows = append(rows, r)
		}
	}
	if *asJSON {
		enc := json.NewEncoder(a.stdout)
		enc.SetIndent("", "  ")
		if rows == nil {
			rows = []RouteInfo{}
		}
		return enc.Encode(rows)
	}
	tw := tabwriter.NewWriter(a.stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "Name\tVerb\tPath\tHandler")
	for _, r := range rows {
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n", r.Name, r.Method, r.Pattern, r.Handler)
	}
	return tw.Flush()
}
