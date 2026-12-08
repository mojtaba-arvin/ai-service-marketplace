package marketplace

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"

	"github.com/jackc/pgx/v5"
)

var (
	ErrPricePublishConflict = errors.New("active price version changed; reload before publishing")
	ErrInvalidPricePublishInput = errors.New("invalid price publication input")
	ErrPricePublishIdempotencyConflict = errors.New("price publication idempotency key reused with different payload")
)

func pricePublicationID(menuID, key string) string {
	sum := sha256.Sum256([]byte(menuID + "\x00" + key))
	return "price-version-" + hex.EncodeToString(sum[:])
}

// PublishMarketPriceVersion atomically authorizes a platform catalog operator,
// validates the configured market and visibility, and publishes an immutable
// version. The deterministic version ID makes same-key replay durable without
// a second idempotency table; a different payload under the same key conflicts.
func (s *Store) PublishMarketPriceVersion(
	ctx context.Context,
	actor Actor,
	marketCode, menuID, idempotencyKey string,
	expectedActiveVersionID *string,
	amountMinor int64,
	currency string,
) (PriceVersion, bool, error) {
	marketCode = strings.ToUpper(strings.TrimSpace(marketCode))
	menuID = strings.TrimSpace(menuID)
	idempotencyKey = strings.TrimSpace(idempotencyKey)
	currency = strings.ToUpper(strings.TrimSpace(currency))
	if marketCode == "" || menuID == "" || idempotencyKey == "" || len(idempotencyKey) > 200 {
		return PriceVersion{}, false, ErrInvalidPricePublishInput
	}
	if err := ValidateAmount(amountMinor, currency); err != nil {
		return PriceVersion{}, false, err
	}

	tx, err := s.DB.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return PriceVersion{}, false, err
	}
	defer tx.Rollback(ctx)

	if err = authorizeOperatorTx(ctx, tx, actor, Resource{TenantID: platformTenantID}, ActionCatalogManage); err != nil {
		return PriceVersion{}, false, err
	}

	id := pricePublicationID(menuID, idempotencyKey)
	var prior PriceVersion
	err = tx.QueryRow(ctx, `
		SELECT id,menu_id,version_no,amount_minor,currency,created_at
		FROM service_price_versions WHERE id=$1
	`, id).Scan(&prior.ID, &prior.MenuID, &prior.VersionNo, &prior.AmountMinor, &prior.Currency, &prior.CreatedAt)
	if err == nil {
		if prior.MenuID != menuID || prior.AmountMinor != amountMinor || prior.Currency != currency {
			return PriceVersion{}, false, ErrPricePublishIdempotencyConflict
		}
		if err = tx.Commit(ctx); err != nil {
			return PriceVersion{}, false, err
		}
		return prior, false, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return PriceVersion{}, false, err
	}

	var marketCurrency string
	err = tx.QueryRow(ctx, `
		SELECT currency FROM markets WHERE code=$1 AND enabled=true FOR SHARE
	`, marketCode).Scan(&marketCurrency)
	if errors.Is(err, pgx.ErrNoRows) {
		return PriceVersion{}, false, ErrMarketUnavailable
	}
	if err != nil {
		return PriceVersion{}, false, err
	}
	if marketCurrency != currency {
		return PriceVersion{}, false, ErrPriceUnavailable
	}

	var categoryID string
	var activeVersionID *string
	err = tx.QueryRow(ctx, `
		SELECT category_id,active_version_id
		FROM service_price_menus WHERE id=$1 FOR UPDATE
	`, menuID).Scan(&categoryID, &activeVersionID)
	if errors.Is(err, pgx.ErrNoRows) {
		return PriceVersion{}, false, ErrPriceMenuNotFound
	}
	if err != nil {
		return PriceVersion{}, false, err
	}

	enabled, err := categoryAvailableForOrder(ctx, tx, categoryID)
	if err != nil {
		return PriceVersion{}, false, err
	}
	if !enabled {
		return PriceVersion{}, false, ErrPriceUnavailable
	}
	var visible bool
	err = tx.QueryRow(ctx, `
		SELECT visible FROM market_category_visibility
		WHERE market_code=$1 AND category_id=$2 FOR SHARE
	`, marketCode, categoryID).Scan(&visible)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && !visible) {
		return PriceVersion{}, false, ErrPriceUnavailable
	}
	if err != nil {
		return PriceVersion{}, false, err
	}

	if (activeVersionID == nil) != (expectedActiveVersionID == nil) ||
		(activeVersionID != nil && *activeVersionID != *expectedActiveVersionID) {
		return PriceVersion{}, false, ErrPricePublishConflict
	}

	version, err := s.createPriceVersionTx(ctx, tx, menuID, amountMinor, currency, id)
	if err != nil {
		return PriceVersion{}, false, err
	}
	if err = tx.Commit(ctx); err != nil {
		return PriceVersion{}, false, err
	}
	return version, true, nil
}
