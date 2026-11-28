package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"time"

	"go-api-starter/internal/config"
	"go-api-starter/internal/platform/database"
	"go-api-starter/internal/repository"
	"go-api-starter/internal/service"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) == 0 || args[0] == "-h" || args[0] == "--help" {
		fmt.Fprintln(os.Stderr, "Usage: mcp-token issue|list|revoke [flags]")
		if len(args) == 0 {
			return errors.New("a command is required")
		}
		return nil
	}

	flags := flag.NewFlagSet(args[0], flag.ContinueOnError)
	var userUID, name, tokenUID string
	var ttl time.Duration
	switch args[0] {
	case "issue":
		flags.StringVar(&userUID, "user-uid", "", "UID of the account to bind")
		flags.StringVar(&name, "name", "", "integration name")
		flags.DurationVar(&ttl, "ttl", 30*24*time.Hour, "token lifetime, for example 720h")
	case "list":
		flags.StringVar(&userUID, "user-uid", "", "UID of the account to list tokens for")
	case "revoke":
		flags.StringVar(&tokenUID, "id", "", "token UID (not the bearer secret)")
	default:
		return fmt.Errorf("unknown command %q", args[0])
	}
	if err := flags.Parse(args[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if flags.NArg() != 0 {
		return errors.New("unexpected positional arguments")
	}

	cfg := config.Load()
	db, err := database.InitFromConfig(cfg.Database)
	if err != nil {
		return fmt.Errorf("connect to database: %w", err)
	}
	defer func() { _ = db.Close() }()

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	tokens := service.NewMCPTokenService(repository.NewMCPTokenRepository(db))
	switch args[0] {
	case "issue":
		token, secret, err := tokens.Issue(ctx, userUID, name, ttl)
		if err != nil {
			return err
		}
		fmt.Fprintf(os.Stderr, "Issued MCP token %s, expires %s. Store the token now.\n", token.UID, timestamp(token.ExpiresAtUnix))
		_, err = fmt.Fprintln(os.Stdout, secret)
		return err
	case "list":
		items, err := tokens.List(ctx, userUID)
		if err != nil {
			return err
		}
		for _, token := range items {
			status := "active"
			switch {
			case token.RevokedAtUnix.Valid:
				status = "revoked"
			case token.ExpiresAtUnix <= time.Now().Unix():
				status = "expired"
			}
			fmt.Printf("%s\t%q\t%s\tissued=%s\texpires=%s\n", token.UID, token.Name, status, timestamp(token.CreatedAtUnix), timestamp(token.ExpiresAtUnix))
		}
	case "revoke":
		changed, err := tokens.Revoke(ctx, tokenUID)
		if err != nil {
			return err
		}
		if changed {
			fmt.Fprintln(os.Stderr, "MCP token revoked.")
		} else {
			fmt.Fprintln(os.Stderr, "No active token changed.")
		}
	}
	return nil
}

func timestamp(unix int64) string {
	return time.Unix(unix, 0).UTC().Format(time.RFC3339)
}
