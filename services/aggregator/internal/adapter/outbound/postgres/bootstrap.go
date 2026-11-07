package postgres

import (
	"context"
	"errors"
	"fmt"
	"github.com/jackc/pgx/v5"
	"regexp"
	"time"
)

// Account is the application role and database the Aggregator owns on every shard.
type Account struct {
	Role, Password, Database string
}

var identifier = regexp.MustCompile(`^[a-z_][a-z0-9_]{0,62}$`)

const (
	sqlRoleExists     = `SELECT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = $1)`
	sqlDatabaseExists = `SELECT EXISTS (SELECT 1 FROM pg_database WHERE datname = $1)`
)

// EnsureAccount creates the application role and database when they are missing,
// and resets the role password so a rotated Secret takes effect. Only the migration
// Job holds the superuser URL; the Aggregator itself never does.
func EnsureAccount(ctx context.Context, superuserURL string, account Account) error {
	if !identifier.MatchString(account.Role) || !identifier.MatchString(account.Database) || account.Password == "" {
		return errors.New("invalid application role or database name")
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	conn, err := pgx.Connect(ctx, superuserURL)
	if err != nil {
		return fmt.Errorf("superuser connection: %w", err)
	}
	defer conn.Close(context.Background())
	if err = ensureRole(ctx, conn, account); err != nil {
		return err
	}
	return ensureDatabase(ctx, conn, account)
}

func ensureRole(ctx context.Context, conn *pgx.Conn, account Account) error {
	var exists bool
	if err := conn.QueryRow(ctx, sqlRoleExists, account.Role).Scan(&exists); err != nil {
		return err
	}
	verb := "CREATE"
	if exists {
		verb = "ALTER"
	}
	statement := fmt.Sprintf("%s ROLE %s LOGIN PASSWORD %s", verb, pgx.Identifier{account.Role}.Sanitize(), quoteLiteral(account.Password))
	_, err := conn.Exec(ctx, statement)
	return err
}

func ensureDatabase(ctx context.Context, conn *pgx.Conn, account Account) error {
	var exists bool
	if err := conn.QueryRow(ctx, sqlDatabaseExists, account.Database).Scan(&exists); err != nil || exists {
		return err
	}
	statement := fmt.Sprintf("CREATE DATABASE %s OWNER %s", pgx.Identifier{account.Database}.Sanitize(), pgx.Identifier{account.Role}.Sanitize())
	_, err := conn.Exec(ctx, statement)
	return err
}

// quoteLiteral quotes a string literal for statements that cannot take parameters.
func quoteLiteral(value string) string {
	escaped := make([]rune, 0, len(value)+2)
	escaped = append(escaped, '\'')
	for _, r := range value {
		if r == '\'' {
			escaped = append(escaped, '\'')
		}
		escaped = append(escaped, r)
	}
	return string(append(escaped, '\''))
}
