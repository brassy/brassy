package main

import (
	"bytes"
	"context"
	"strings"
	"testing"
)

func TestUserCommands(t *testing.T) {
	ctx := context.Background()
	data := t.TempDir()
	run := func(stdin string, args ...string) (string, error) {
		var out, errOut bytes.Buffer
		err := runUser(
			ctx,
			append(args, "--data", data),
			userIO{stdin: strings.NewReader(stdin), stdout: &out, stderr: &errOut},
			nil,
		)
		return out.String(), err
	}

	if out, err := run("", "list"); err != nil || !strings.Contains(out, "No accounts") {
		t.Fatalf("list empty = %q, %v", out, err)
	}
	if out, err := run(
		"correct horse battery\n",
		"add",
		"alice",
		"--admin",
	); err != nil ||
		!strings.Contains(out, `Created admin "alice"`) {
		t.Fatalf("add = %q, %v", out, err)
	}
	if _, err := run("password\n", "add", "bob"); err == nil || !strings.Contains(err.Error(), "common") {
		t.Fatalf("common password err = %v", err)
	}
	if _, err := run("another fine one", "add", "bob"); err != nil { // no trailing newline
		t.Fatalf("add bob: %v", err)
	}
	if _, err := run("another fine one\n", "add", "ALICE"); err == nil || !strings.Contains(err.Error(), "taken") {
		t.Fatalf("duplicate err = %v", err)
	}
	out, err := run("", "list")
	if err != nil || !strings.Contains(out, "alice") || !strings.Contains(out, "admin") ||
		!strings.Contains(out, "bob") {
		t.Fatalf("list = %q, %v", out, err)
	}
	if _, err := run("a brand new password\n", "passwd", "Bob"); err != nil {
		t.Fatalf("passwd: %v", err)
	}
	if _, err := run("", "delete", "alice"); err == nil || !strings.Contains(err.Error(), "last admin") {
		t.Fatalf("delete last admin err = %v", err)
	}
	if _, err := run("", "delete", "bob"); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if _, err := run("", "delete", "bob"); err == nil || !strings.Contains(err.Error(), "no such account") {
		t.Fatalf("delete missing err = %v", err)
	}
	if _, err := run("", "frobnicate"); err == nil {
		t.Fatal("unknown command accepted")
	}
	if _, err := run("", "list", "--admin"); err == nil {
		t.Fatal("--admin accepted for list")
	}
	if _, err := run("", "add"); err == nil {
		t.Fatal("add without a name accepted")
	}
}

func TestUserPasswordMismatch(t *testing.T) {
	answers := []string{"correct horse battery", "correct horse battary"}
	var out, errOut bytes.Buffer
	err := runUser(context.Background(), []string{"add", "carol", "--data", t.TempDir()}, userIO{
		stdout: &out, stderr: &errOut,
		readPassword: func(string) (string, error) { a := answers[0]; answers = answers[1:]; return a, nil },
	}, nil)
	if err == nil || !strings.Contains(err.Error(), "do not match") {
		t.Fatalf("err = %v", err)
	}
}

func TestRunUserSubcommandArgs(t *testing.T) {
	data := t.TempDir()
	var stderr bytes.Buffer
	// Global flags before "user" are passed on (this must not start the server).
	if err := run([]string{"--data", data, "user", "list"}, &stderr); err != nil {
		t.Fatalf("brassyd --data x user list: %v", err)
	}
	if err := run(
		[]string{"--data", data, "bogus"},
		&stderr,
	); err == nil ||
		!strings.Contains(err.Error(), "unexpected argument") {
		t.Fatalf("unknown positional err = %v", err)
	}
}
