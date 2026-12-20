package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"text/tabwriter"

	"golang.org/x/term"

	"github.com/brassy/brassy/internal/auth"
	"github.com/brassy/brassy/internal/config"
	"github.com/brassy/brassy/internal/store"
)

const userUsage = `Usage:
  brassyd user add <name> [--admin]   create an account (prompts for the password twice)
  brassyd user passwd <name>          set a new password and sign out all sessions
  brassyd user list                   list accounts
  brassyd user delete <name>          delete an account

Without a terminal, the password is read from the first line of standard input.

Flags:
`

// userIO is what the user subcommands read from and write to.
type userIO struct {
	stdin          io.Reader
	stdout, stderr io.Writer
	// readPassword prompts for a password; nil reads from stdin (a terminal or the first line).
	readPassword func(prompt string) (string, error)
}

// runUser runs "brassyd user ...". It opens the database directly, so it works while the server runs.
func runUser(ctx context.Context, args []string, uio userIO, environ []string) error {
	fs := flag.NewFlagSet("brassyd user", flag.ContinueOnError)
	fs.SetOutput(uio.stderr)
	cfgFile := fs.String("config", "", "path to config.yaml")
	dataDir := fs.String("data", "", "data directory (database, artwork cache)")
	admin := fs.Bool("admin", false, "give the new account the admin role (add only)")
	fs.Usage = func() {
		fmt.Fprint(fs.Output(), userUsage)
		fs.PrintDefaults()
	}
	cmd, names, err := parseUserArgs(fs, args)
	if err != nil {
		return err
	}
	if *admin && cmd != "add" {
		return errors.New("user: --admin works only with add")
	}

	overrides := map[string]any{}
	if *dataDir != "" {
		overrides["data_dir"] = *dataDir
	}
	cfg, err := config.Load(config.Options{File: *cfgFile, Environ: environ, Overrides: overrides})
	if err != nil {
		return err
	}
	db, err := store.OpenTool(ctx, filepath.Join(cfg.DataDir, "brassy.db"))
	if err != nil {
		return err
	}
	defer db.Close()
	svc := auth.New(db)
	if uio.readPassword == nil {
		uio.readPassword = stdinPassword(uio.stdin, uio.stderr)
	}

	switch cmd {
	case "add":
		return userAdd(ctx, svc, uio, names[0], *admin, cfg.Auth.Enabled)
	case "passwd":
		return userPasswd(ctx, svc, uio, names[0])
	case "delete":
		return userDelete(ctx, svc, uio, names[0])
	default:
		return userList(ctx, svc, uio)
	}
}

// parseUserArgs parses flags placed before, between and after the positional
// arguments, and returns a known command with the number of names it takes.
func parseUserArgs(fs *flag.FlagSet, args []string) (cmd string, names []string, err error) {
	var pos []string
	for {
		if err := fs.Parse(args); err != nil {
			return "", nil, err
		}
		if fs.NArg() == 0 {
			break
		}
		pos = append(pos, fs.Arg(0))
		args = fs.Args()[1:]
	}
	if len(pos) == 0 {
		fs.Usage()
		return "", nil, errors.New("user: missing command")
	}
	cmd, names = pos[0], pos[1:]
	wantNames := map[string]int{"add": 1, "passwd": 1, "delete": 1, "list": 0}
	n, ok := wantNames[cmd]
	if !ok {
		fs.Usage()
		return "", nil, fmt.Errorf("user: unknown command %q", cmd)
	}
	if len(names) != n {
		fs.Usage()
		return "", nil, fmt.Errorf("user %s: want %d name(s), got %d", cmd, n, len(names))
	}
	return cmd, names, nil
}

func userAdd(ctx context.Context, svc *auth.Service, uio userIO, name string, admin, authEnabled bool) error {
	pw, err := newPassword(uio, name)
	if err != nil {
		return err
	}
	u, err := svc.CreateUser(ctx, name, pw, admin)
	if err != nil {
		return userError(err)
	}
	fmt.Fprintf(uio.stdout, "Created %s %q.\n", userRole(u), u.Username)
	if !authEnabled {
		fmt.Fprintln(uio.stdout, "Logins are off until auth.enabled is set to true.")
	}
	return nil
}

func userPasswd(ctx context.Context, svc *auth.Service, uio userIO, name string) error {
	u, err := svc.UserByName(ctx, name)
	if err != nil {
		return userError(err)
	}
	pw, err := newPassword(uio, u.Username)
	if err != nil {
		return err
	}
	if err := svc.SetPassword(ctx, u.ID, pw, 0); err != nil {
		return userError(err)
	}
	fmt.Fprintf(uio.stdout, "Changed the password of %q and signed out all of its sessions.\n", u.Username)
	return nil
}

func userDelete(ctx context.Context, svc *auth.Service, uio userIO, name string) error {
	u, err := svc.UserByName(ctx, name)
	if err != nil {
		return userError(err)
	}
	if err := svc.DeleteUser(ctx, u.ID); err != nil {
		return userError(err)
	}
	fmt.Fprintf(uio.stdout, "Deleted %q.\n", u.Username)
	return nil
}

func userList(ctx context.Context, svc *auth.Service, uio userIO) error {
	users, err := svc.Users(ctx)
	if err != nil {
		return err
	}
	if len(users) == 0 {
		fmt.Fprintln(uio.stdout, "No accounts. Create one with: brassyd user add <name> --admin")
		return nil
	}
	tw := tabwriter.NewWriter(uio.stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "USERNAME\tROLE\tCREATED")
	for _, u := range users {
		fmt.Fprintf(tw, "%s\t%s\t%s\n", u.Username, userRole(u), u.CreatedAt.Format("2006-01-02"))
	}
	return tw.Flush()
}

func userRole(u auth.User) string {
	if u.IsAdmin {
		return "admin"
	}
	return "user"
}

// newPassword asks for a password (twice on a terminal) and checks it against the policy
// before anything is written.
func newPassword(uio userIO, username string) (string, error) {
	pw, err := uio.readPassword("Password: ")
	if err != nil {
		return "", err
	}
	if err := auth.CheckPassword(username, pw); err != nil {
		return "", userError(err)
	}
	if again, err := uio.readPassword("Repeat password: "); err != nil {
		return "", err
	} else if again != pw {
		return "", errors.New("the passwords do not match")
	}
	return pw, nil
}

// stdinPassword reads passwords from a terminal without echo, or else the first line of stdin
// (once; the repeat prompt then returns the same line).
func stdinPassword(stdin io.Reader, stderr io.Writer) func(string) (string, error) {
	if f, ok := stdin.(*os.File); ok && term.IsTerminal(int(f.Fd())) {
		return func(prompt string) (string, error) {
			fmt.Fprint(stderr, prompt)
			b, err := term.ReadPassword(int(f.Fd()))
			fmt.Fprintln(stderr)
			return string(b), err
		}
	}
	var line *string
	return func(string) (string, error) {
		if line == nil {
			s, err := bufio.NewReader(stdin).ReadString('\n')
			if err != nil && (!errors.Is(err, io.EOF) || s == "") {
				return "", errors.New("no password on standard input")
			}
			s = strings.TrimRight(s, "\r\n")
			line = &s
		}
		return *line, nil
	}
}

// userError turns auth errors into messages for the command line.
func userError(err error) error {
	var pe *auth.PolicyError
	switch {
	case errors.As(err, &pe):
		return errors.New(pe.Msg)
	case errors.Is(err, auth.ErrNotFound):
		return errors.New("no such account")
	case errors.Is(err, auth.ErrUsernameTaken):
		return errors.New("that username is already taken")
	case errors.Is(err, auth.ErrLastAdmin):
		return errors.New("the last admin cannot be deleted; make another account an admin first")
	}
	return err
}
