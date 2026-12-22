package marketplace

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

type priceMenuIdentityGuardFixture struct {
	menuID         string
	categoryID     string
	otherCategoryID string
	marketCode     string
	identityID     string
	serviceCode    string
}

func newPriceMenuIdentityGuardFixture(t *testing.T, ctx context.Context, pool *pgxpool.Pool) priceMenuIdentityGuardFixture {
	t.Helper()

	seed, err := newID()
	if err != nil {
		t.Fatal(err)
	}
	categoryID, err := newID()
	if err != nil {
		t.Fatal(err)
	}
	otherCategoryID, err := newID()
	if err != nil {
		t.Fatal(err)
	}
	menuID, err := newID()
	if err != nil {
		t.Fatal(err)
	}
	identityID, err := newID()
	if err != nil {
		t.Fatal(err)
	}
	marketCode := unusedServicePackageTestMarket(t, ctx, pool)
	suffix := strings.ToLower(strings.ReplaceAll(seed[:8], "-", ""))
	serviceCode := "identity-guard-" + suffix

	for index, id := range []string{categoryID, otherCategoryID} {
		slug := fmt.Sprintf("identity-guard-%s-%d", suffix, index)
		if _, err := pool.Exec(ctx, `
			INSERT INTO service_categories(id,slug,display_name,enabled)
			VALUES($1,$2,'Identity guard test category',true)
		`, id, slug); err != nil {
			t.Fatalf("insert identity-guard category %s: %v", id, err)
		}
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO markets(code,default_locale,currency,timezone,policy_version,enabled)
		VALUES($1,'en','USD','UTC',$2,true)
	`, marketCode, "identity-guard-"+suffix); err != nil {
		t.Fatalf("insert identity-guard market: %v", err)
	}
	phone := fmt.Sprintf("+1%014d", time.Now().UnixNano()%100000000000000)
	if _, err := pool.Exec(ctx, `
		INSERT INTO phone_identities(id,phone_e164)
		VALUES($1,$2)
	`, identityID, phone); err != nil {
		t.Fatalf("insert identity-guard creator: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO service_price_menus(id,category_id,service_code)
		VALUES($1,$2,$3)
	`, menuID, categoryID, serviceCode); err != nil {
		t.Fatalf("insert identity-guard menu: %v", err)
	}

	return priceMenuIdentityGuardFixture{
		menuID: menuID, categoryID: categoryID, otherCategoryID: otherCategoryID,
		marketCode: marketCode, identityID: identityID, serviceCode: serviceCode,
	}
}

func insertPriceMenuIdentityGuardPriceVersion(t *testing.T, ctx context.Context, pool *pgxpool.Pool, fixture priceMenuIdentityGuardFixture) string {
	t.Helper()
	id, err := newID()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO service_price_versions(id,menu_id,version_no,amount_minor,currency)
		VALUES($1,$2,1,4500,'USD')
	`, id, fixture.menuID); err != nil {
		t.Fatalf("insert referenced price version: %v", err)
	}
	return id
}

func insertPriceMenuIdentityGuardPackage(t *testing.T, ctx context.Context, pool *pgxpool.Pool, fixture priceMenuIdentityGuardFixture) string {
	t.Helper()
	id, err := newID()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO service_packages(id,market_code,price_menu_id,created_by_identity_id)
		VALUES($1,$2,$3,$4)
	`, id, fixture.marketCode, fixture.menuID, fixture.identityID); err != nil {
		t.Fatalf("insert referenced service package: %v", err)
	}
	return id
}

func requirePriceMenuIdentityGuardError(t *testing.T, err error) {
	t.Helper()
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) {
		t.Fatalf("error = %v, want PostgreSQL constraint violation", err)
	}
	if pgErr.Code != "23514" || pgErr.ConstraintName != "service_price_menus_referenced_identity_immutable" {
		t.Fatalf("PostgreSQL error = code %s constraint %q, want 23514 / service_price_menus_referenced_identity_immutable: %v",
			pgErr.Code, pgErr.ConstraintName, err)
	}
}

func requirePriceMenuIdentityLockTimeout(t *testing.T, err error) {
	t.Helper()
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != "55P03" {
		t.Fatalf("concurrent statement error = %v, want lock_timeout SQLSTATE 55P03", err)
	}
}

func TestReferencedPriceMenuIdentityCannotChange(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL is not configured")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	applyServicePackageTestMigrations(t, ctx, pool)

	t.Run("price version reference", func(t *testing.T) {
		fixture := newPriceMenuIdentityGuardFixture(t, ctx, pool)
		priceVersionID := insertPriceMenuIdentityGuardPriceVersion(t, ctx, pool, fixture)

		// Unchanged identity and unrelated active-version updates remain valid.
		if _, err := pool.Exec(ctx, `
			UPDATE service_price_menus
			   SET category_id=$2, service_code=$3
			 WHERE id=$1
		`, fixture.menuID, fixture.categoryID, fixture.serviceCode); err != nil {
			t.Fatalf("unchanged identity update: %v", err)
		}
		if _, err := pool.Exec(ctx, `
			UPDATE service_price_menus SET active_version_id=$2 WHERE id=$1
		`, fixture.menuID, priceVersionID); err != nil {
			t.Fatalf("active_version_id update must remain allowed: %v", err)
		}

		_, err := pool.Exec(ctx, "UPDATE service_price_menus SET category_id=$2 WHERE id=$1", fixture.menuID, fixture.otherCategoryID)
		requirePriceMenuIdentityGuardError(t, err)
		_, err = pool.Exec(ctx, "UPDATE service_price_menus SET service_code=$2 WHERE id=$1", fixture.menuID, fixture.serviceCode+"-changed")
		requirePriceMenuIdentityGuardError(t, err)
	})

	t.Run("package reference", func(t *testing.T) {
		fixture := newPriceMenuIdentityGuardFixture(t, ctx, pool)
		insertPriceMenuIdentityGuardPackage(t, ctx, pool, fixture)

		if _, err := pool.Exec(ctx, `
			UPDATE service_price_menus
			   SET category_id=$2, service_code=$3
			 WHERE id=$1
		`, fixture.menuID, fixture.categoryID, fixture.serviceCode); err != nil {
			t.Fatalf("unchanged identity update: %v", err)
		}
		_, err := pool.Exec(ctx, "UPDATE service_price_menus SET category_id=$2 WHERE id=$1", fixture.menuID, fixture.otherCategoryID)
		requirePriceMenuIdentityGuardError(t, err)
		_, err = pool.Exec(ctx, "UPDATE service_price_menus SET service_code=$2 WHERE id=$1", fixture.menuID, fixture.serviceCode+"-changed")
		requirePriceMenuIdentityGuardError(t, err)
	})
}

func TestPriceMenuIdentityAndReferenceInsertsSerialize(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL is not configured")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	applyServicePackageTestMigrations(t, ctx, pool)

	type referenceKind string
	const (
		priceVersionReference referenceKind = "price_version"
		packageReference     referenceKind = "package"
	)
	insertReference := func(t *testing.T, tx pgx.Tx, kind referenceKind, fixture priceMenuIdentityGuardFixture) {
		t.Helper()
		switch kind {
		case priceVersionReference:
			id, err := newID()
			if err != nil {
				t.Fatal(err)
			}
			_, err = tx.Exec(ctx, `
				INSERT INTO service_price_versions(id,menu_id,version_no,amount_minor,currency)
				VALUES($1,$2,1,4500,'USD')
			`, id, fixture.menuID)
			if err != nil {
				t.Fatalf("insert price-version reference: %v", err)
			}
		case packageReference:
			id, err := newID()
			if err != nil {
				t.Fatal(err)
			}
			_, err = tx.Exec(ctx, `
				INSERT INTO service_packages(id,market_code,price_menu_id,created_by_identity_id)
				VALUES($1,$2,$3,$4)
			`, id, fixture.marketCode, fixture.menuID, fixture.identityID)
			if err != nil {
				t.Fatalf("insert package reference: %v", err)
			}
		default:
			t.Fatalf("unknown reference kind %q", kind)
		}
	}
	insertReferenceAfterUpdate := func(t *testing.T, kind referenceKind, fixture priceMenuIdentityGuardFixture) {
		t.Helper()
		tx, err := pool.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback(ctx)
		insertReference(t, tx, kind, fixture)
		if err := tx.Commit(ctx); err != nil {
			t.Fatalf("commit reference after identity update: %v", err)
		}
	}
	updateIdentity := func(t *testing.T, tx pgx.Tx, fixture priceMenuIdentityGuardFixture) error {
		t.Helper()
		_, err := tx.Exec(ctx, `
			UPDATE service_price_menus SET service_code=$2 WHERE id=$1
		`, fixture.menuID, fixture.serviceCode+"-updated")
		return err
	}

	for _, kind := range []referenceKind{priceVersionReference, packageReference} {
		t.Run(string(kind)+"/reference-insert-first", func(t *testing.T) {
			fixture := newPriceMenuIdentityGuardFixture(t, ctx, pool)
			referenceTx, err := pool.Begin(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer referenceTx.Rollback(ctx)
			insertReference(t, referenceTx, kind, fixture)

			updateTx, err := pool.Begin(ctx)
			if err != nil {
				t.Fatal(err)
			}
			_, err = updateTx.Exec(ctx, "SET LOCAL lock_timeout = '100ms'")
			if err != nil {
				t.Fatal(err)
			}
			err = updateIdentity(t, updateTx, fixture)
			requirePriceMenuIdentityLockTimeout(t, err)
			_ = updateTx.Rollback(ctx)

			if err := referenceTx.Commit(ctx); err != nil {
				t.Fatalf("commit reference-first transaction: %v", err)
			}
			_, err = pool.Exec(ctx, `
				UPDATE service_price_menus SET service_code=$2 WHERE id=$1
			`, fixture.menuID, fixture.serviceCode+"-updated")
			requirePriceMenuIdentityGuardError(t, err)
		})

		t.Run(string(kind)+"/identity-update-first", func(t *testing.T) {
			fixture := newPriceMenuIdentityGuardFixture(t, ctx, pool)
			updateTx, err := pool.Begin(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer updateTx.Rollback(ctx)
			if err := updateIdentity(t, updateTx, fixture); err != nil {
				t.Fatalf("update unreferenced menu identity: %v", err)
			}

			insertTx, err := pool.Begin(ctx)
			if err != nil {
				t.Fatal(err)
			}
			_, err = insertTx.Exec(ctx, "SET LOCAL lock_timeout = '100ms'")
			if err != nil {
				t.Fatal(err)
			}
			// The INSERT trigger must wait for the identity UPDATE transaction.
			id, err := newID()
			if err != nil {
				t.Fatal(err)
			}
			switch kind {
			case priceVersionReference:
				_, err = insertTx.Exec(ctx, `
					INSERT INTO service_price_versions(id,menu_id,version_no,amount_minor,currency)
					VALUES($1,$2,1,4500,'USD')
				`, id, fixture.menuID)
			case packageReference:
				_, err = insertTx.Exec(ctx, `
					INSERT INTO service_packages(id,market_code,price_menu_id,created_by_identity_id)
					VALUES($1,$2,$3,$4)
				`, id, fixture.marketCode, fixture.menuID, fixture.identityID)
			}
			requirePriceMenuIdentityLockTimeout(t, err)
			_ = insertTx.Rollback(ctx)

			if err := updateTx.Commit(ctx); err != nil {
				t.Fatalf("commit identity-update-first transaction: %v", err)
			}
			insertReferenceAfterUpdate(t, kind, fixture)

			var storedServiceCode string
			if err := pool.QueryRow(ctx, "SELECT service_code FROM service_price_menus WHERE id=$1", fixture.menuID).Scan(&storedServiceCode); err != nil {
				t.Fatal(err)
			}
			if storedServiceCode != fixture.serviceCode+"-updated" {
				t.Fatalf("stored service code = %q, want updated identity %q", storedServiceCode, fixture.serviceCode+"-updated")
			}
		})
	}
}
