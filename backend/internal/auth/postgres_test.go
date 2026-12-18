package auth

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"net/url"
	"os"
	"testing"

	_ "github.com/jackc/pgx/v5/stdlib"
)

// Set TEST_DATABASE_URL to a disposable PostgreSQL database to exercise real persistence.
func TestPostgresBootstrapAndSessionLifecycle(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL not configured")
	}
	ctx := context.Background()
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	random := make([]byte, 8)
	if _, err = rand.Read(random); err != nil {
		t.Fatal(err)
	}
	schema := "test_" + hex.EncodeToString(random)
	if _, err = db.ExecContext(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if _, err := db.ExecContext(ctx, "DROP SCHEMA "+schema+" CASCADE"); err != nil {
			t.Error(err)
		}
	}()
	u, err := url.Parse(dsn)
	if err != nil {
		t.Fatal(err)
	}
	query := u.Query()
	query.Set("search_path", schema)
	u.RawQuery = query.Encode()
	store, err := Open(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if err = store.Initialize(ctx, "admin", "initial password"); err != nil {
		t.Fatal(err)
	}
	if err = store.Initialize(ctx, "different-admin", "different password"); err != nil {
		t.Fatal(err)
	}
	if _, err = store.Login(ctx, "different-admin", "different password", false); err != ErrUnauthorized {
		t.Fatalf("initialization repeated: %v", err)
	}
	if _, err = store.db.ExecContext(ctx, `UPDATE users SET temporary_password_expires_at=now()-interval '1 second' WHERE username='admin'`); err != nil {
		t.Fatal(err)
	}
	if _, err = store.Login(ctx, "admin", "initial password", false); err != ErrUnauthorized {
		t.Fatalf("expired temporary password accepted: %v", err)
	}
	if _, err = store.db.ExecContext(ctx, `UPDATE users SET temporary_password_expires_at=now()+interval '1 day' WHERE username='admin'`); err != nil {
		t.Fatal(err)
	}
	first, err := store.Login(ctx, "admin", "initial password", false)
	if err != nil || !first.MustChangePassword {
		t.Fatalf("first login: %+v %v", first, err)
	}
	second, err := store.Login(ctx, "admin", "initial password", true)
	if err != nil {
		t.Fatal(err)
	}
	changed, err := store.ChangePassword(ctx, first.Token, "initial password", "new secure password")
	if err != nil || changed.MustChangePassword {
		t.Fatalf("password change: %+v %v", changed, err)
	}
	for _, old := range []string{first.Token, second.Token} {
		if _, err = store.Me(ctx, old); err != ErrUnauthorized {
			t.Fatalf("old session still valid: %v", err)
		}
	}
	if _, err = store.Login(ctx, "admin", "initial password", false); err != ErrUnauthorized {
		t.Fatalf("old password accepted: %v", err)
	}
	if _, err = store.Me(ctx, changed.Token); err != nil {
		t.Fatalf("new session rejected: %v", err)
	}
	if err = store.Logout(ctx, changed.Token); err != nil {
		t.Fatal(err)
	}
	if _, err = store.Me(ctx, changed.Token); err != ErrUnauthorized {
		t.Fatalf("logout session still valid: %v", err)
	}
}
