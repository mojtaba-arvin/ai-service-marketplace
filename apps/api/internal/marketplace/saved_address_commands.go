package marketplace

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/adapters"
	"github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/marketconfig"
)

var (
	ErrSavedAddressIdempotencyConflict = errors.New("saved-address idempotency key was reused with a different request")
	ErrSavedAddressIdempotencyKeyRequired = errors.New("Idempotency-Key is required for saved-address mutations")
)

type SavedAddressCommandReceipt struct {
	AddressID string `json:"address_id"`
	Replayed  bool   `json:"replayed"`
}

type SavedAddressCommandResult struct {
	Address   *SavedAddress
	Receipt   SavedAddressCommandReceipt
	StatusCode int
	Replayed  bool
}

type savedAddressCommandHashPayload struct {
	Operation  string            `json:"operation"`
	MarketCode string            `json:"market_code"`
	Locale     string            `json:"locale"`
	AddressID  string            `json:"address_id,omitempty"`
	Input      *SavedAddressInput `json:"input,omitempty"`
	GeocoderID string            `json:"geocoder_id,omitempty"`
}

func savedAddressCommandHashes(key string, payload savedAddressCommandHashPayload) ([32]byte, [32]byte, error) {
	keyHash := sha256.Sum256([]byte(key))
	raw, err := json.Marshal(payload)
	if err != nil {
		return [32]byte{}, [32]byte{}, err
	}
	return keyHash, sha256.Sum256(raw), nil
}


 // LookupSavedAddressCommand lets the HTTP layer recognize a completed replay
 // before invoking an optional geocoder. MutateSavedAddress repeats the lookup
 // under the per-key transaction lock, so this read is only an optimization and
 // never the concurrency or correctness boundary.
 func (s *Store) LookupSavedAddressCommand(
  ctx context.Context,
  actor Actor,
  registry *marketconfig.Registry,
  marketID, locale, operation, addressID, idempotencyKey, geocoderID string,
  input SavedAddressInput,
 ) (SavedAddressCommandResult, bool, error) {
  operation = strings.TrimSpace(operation)
  addressID = strings.TrimSpace(addressID)
  idempotencyKey = strings.TrimSpace(idempotencyKey)
  geocoderID = strings.TrimSpace(geocoderID)
  if err := validateAddressActor(actor); err != nil {
   return SavedAddressCommandResult{}, false, err
  }
  if err := validateAddressScope(registry, marketID, locale); err != nil {
   return SavedAddressCommandResult{}, false, err
  }
  if idempotencyKey == "" || len(idempotencyKey) > 200 {
   return SavedAddressCommandResult{}, false, ErrSavedAddressIdempotencyKeyRequired
  }
  var hashInput *SavedAddressInput
  if operation == "create" || operation == "update" {
   copyInput := input
   hashInput = &copyInput
  }
  keyHash, requestHash, err := savedAddressCommandHashes(idempotencyKey, savedAddressCommandHashPayload{
   Operation: operation, MarketCode: marketID, Locale: locale,
   AddressID: addressID, Input: hashInput, GeocoderID: geocoderID,
  })
  if err != nil {
   return SavedAddressCommandResult{}, false, err
  }
  var storedHash []byte
  var storedAddressID string
  err = s.DB.QueryRow(ctx, `
   SELECT request_hash,address_id
   FROM saved_address_commands
   WHERE tenant_id=$1 AND actor_identity_id=$2 AND market_code=$3
     AND locale=$4 AND operation=$5 AND idempotency_key_hash=$6
  `, actor.TenantID, actor.SubjectID, marketID, locale, operation, keyHash[:]).
   Scan(&storedHash, &storedAddressID)
  if errors.Is(err, pgx.ErrNoRows) {
   return SavedAddressCommandResult{}, false, nil
  }
  if err != nil {
   return SavedAddressCommandResult{}, false, err
  }
  if !bytes.Equal(storedHash, requestHash[:]) {
   return SavedAddressCommandResult{}, false, ErrSavedAddressIdempotencyConflict
  }
  return SavedAddressCommandResult{
   Receipt: SavedAddressCommandReceipt{AddressID: storedAddressID, Replayed: true},
   StatusCode: 200,
   Replayed: true,
  }, true, nil
 }

// MutateSavedAddress applies a saved-address mutation and its non-PII replay
// receipt in one transaction. Replays return only the opaque address ID; they
// never re-read an address that may since have changed or been deleted.
func (s *Store) MutateSavedAddress(
	ctx context.Context,
	actor Actor,
	registry *marketconfig.Registry,
	marketID, locale, operation, addressID, idempotencyKey, geocoderID string,
	input SavedAddressInput,
	geocoded *adapters.GeocodeResult,
) (SavedAddressCommandResult, error) {
	operation = strings.TrimSpace(operation)
	addressID = strings.TrimSpace(addressID)
	idempotencyKey = strings.TrimSpace(idempotencyKey)
	geocoderID = strings.TrimSpace(geocoderID)
	if err := validateAddressActor(actor); err != nil {
		return SavedAddressCommandResult{}, err
	}
	if err := validateAddressScope(registry, marketID, locale); err != nil {
		return SavedAddressCommandResult{}, err
	}
	if idempotencyKey == "" || len(idempotencyKey) > 200 {
		return SavedAddressCommandResult{}, ErrSavedAddressIdempotencyKeyRequired
	}
	switch operation {
	case "create":
		if addressID != "" || input.CountryCode != marketID {
			return SavedAddressCommandResult{}, ErrInvalidAddress
		}
		if err := validateSavedAddress(input); err != nil {
			return SavedAddressCommandResult{}, err
		}
	case "update":
		if addressID == "" || input.CountryCode != marketID {
			return SavedAddressCommandResult{}, ErrInvalidAddress
		}
		if err := validateSavedAddress(input); err != nil {
			return SavedAddressCommandResult{}, err
		}
	case "delete", "default":
		if addressID == "" || geocoderID != "" || geocoded != nil {
			return SavedAddressCommandResult{}, ErrInvalidAddress
		}
	default:
		return SavedAddressCommandResult{}, ErrInvalidAddress
	}
	if err := validateGeocodeResult(geocoded); err != nil {
		return SavedAddressCommandResult{}, err
	}

	var hashInput *SavedAddressInput
	if operation == "create" || operation == "update" {
		copyInput := input
		hashInput = &copyInput
	}
	keyHash, requestHash, err := savedAddressCommandHashes(idempotencyKey, savedAddressCommandHashPayload{
		Operation: operation, MarketCode: marketID, Locale: locale,
		AddressID: addressID, Input: hashInput, GeocoderID: geocoderID,
	})
	if err != nil {
		return SavedAddressCommandResult{}, err
	}
	keyDigest := hex.EncodeToString(keyHash[:])
	lockMaterial := fmt.Sprintf("%d:%s|%d:%s|%s|%s|%s|%s",
		len(actor.TenantID), actor.TenantID, len(actor.SubjectID), actor.SubjectID,
		marketID, locale, operation, keyDigest)

	tx, err := s.DB.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return SavedAddressCommandResult{}, err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1,0))`, lockMaterial); err != nil {
		return SavedAddressCommandResult{}, err
	}

	var existingHash []byte
	var existingAddressID string
	err = tx.QueryRow(ctx, `
		SELECT request_hash,address_id
		FROM saved_address_commands
		WHERE tenant_id=$1 AND actor_identity_id=$2 AND market_code=$3
		  AND locale=$4 AND operation=$5 AND idempotency_key_hash=$6
		FOR UPDATE
	`, actor.TenantID, actor.SubjectID, marketID, locale, operation, keyHash[:]).
		Scan(&existingHash, &existingAddressID)
	if err == nil {
		if !bytes.Equal(existingHash, requestHash[:]) {
			return SavedAddressCommandResult{}, ErrSavedAddressIdempotencyConflict
		}
		if err = tx.Commit(ctx); err != nil {
			return SavedAddressCommandResult{}, err
		}
		return SavedAddressCommandResult{
			Receipt: SavedAddressCommandReceipt{AddressID: existingAddressID, Replayed: true},
			StatusCode: 200, Replayed: true,
		}, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return SavedAddressCommandResult{}, err
	}

	result := SavedAddressCommandResult{StatusCode: 200}
	switch operation {
	case "create":
		item, createErr := createSavedAddressTx(ctx, tx, actor, marketID, locale, input, geocoded)
		if createErr != nil {
			return SavedAddressCommandResult{}, createErr
		}
		result.Address = &item
		result.Receipt.AddressID = item.ID
		result.StatusCode = 201
	case "update":
		item, updateErr := updateSavedAddressTx(ctx, tx, actor, marketID, locale, addressID, input, geocoded)
		if updateErr != nil {
			return SavedAddressCommandResult{}, updateErr
		}
		result.Address = &item
		result.Receipt.AddressID = item.ID
	case "delete":
		tag, deleteErr := tx.Exec(ctx, `
			DELETE FROM customer_addresses
			WHERE id=$1 AND identity_id=$2 AND tenant_id=$3 AND market_code=$4 AND locale=$5
		`, addressID, actor.SubjectID, actor.TenantID, marketID, locale)
		if deleteErr != nil {
			var pgErr *pgconn.PgError
			if errors.As(deleteErr, &pgErr) && pgErr.Code == "23503" {
				return SavedAddressCommandResult{}, ErrAddressReferenced
			}
			return SavedAddressCommandResult{}, deleteErr
		}
		if tag.RowsAffected() != 1 {
			return SavedAddressCommandResult{}, ErrAddressNotFound
		}
		result.Receipt.AddressID = addressID
		result.StatusCode = 204
	case "default":
		// Preserve the existing one-default-per-market invariant across locales
		// and serialize different idempotency keys for the same customer/market.
		defaultLock := fmt.Sprintf("saved-address-default|%d:%s|%d:%s|%s", len(actor.TenantID), actor.TenantID, len(actor.SubjectID), actor.SubjectID, marketID)
		if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1,0))`, defaultLock); err != nil {
			return SavedAddressCommandResult{}, err
		}
		var found string
		err = tx.QueryRow(ctx, `
			SELECT id FROM customer_addresses
			WHERE id=$1 AND identity_id=$2 AND tenant_id=$3 AND market_code=$4 AND locale=$5
			FOR UPDATE
		`, addressID, actor.SubjectID, actor.TenantID, marketID, locale).Scan(&found)
		if errors.Is(err, pgx.ErrNoRows) {
			return SavedAddressCommandResult{}, ErrAddressNotFound
		}
		if err != nil {
			return SavedAddressCommandResult{}, err
		}
		if _, err = tx.Exec(ctx, `
			UPDATE customer_addresses SET is_default=false,updated_at=now()
			WHERE identity_id=$1 AND tenant_id=$2 AND market_code=$3 AND is_default=true
		`, actor.SubjectID, actor.TenantID, marketID); err != nil {
			return SavedAddressCommandResult{}, err
		}
		if _, err = tx.Exec(ctx, `
			UPDATE customer_addresses SET is_default=true,updated_at=now() WHERE id=$1
		`, addressID); err != nil {
			return SavedAddressCommandResult{}, err
		}
		result.Receipt.AddressID = addressID
	}

	commandID, err := newID()
	if err != nil {
		return SavedAddressCommandResult{}, err
	}
	if _, err = tx.Exec(ctx, `
		INSERT INTO saved_address_commands
			(id,tenant_id,actor_identity_id,market_code,locale,operation,
			 idempotency_key_hash,request_hash,address_id,result_code)
		VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)
	`, commandID, actor.TenantID, actor.SubjectID, marketID, locale, operation,
		keyHash[:], requestHash[:], result.Receipt.AddressID, result.StatusCode); err != nil {
		return SavedAddressCommandResult{}, err
	}
	if err = tx.Commit(ctx); err != nil {
		return SavedAddressCommandResult{}, err
	}
	return result, nil
}

func createSavedAddressTx(ctx context.Context, tx pgx.Tx, actor Actor, marketID, locale string, input SavedAddressInput, geocoded *adapters.GeocodeResult) (SavedAddress, error) {
	id, err := newID()
	if err != nil {
		return SavedAddress{}, err
	}
	formatted, latitude, longitude, provider, version := savedAddressGeocodeFields(input, geocoded)
	var out SavedAddress
	err = tx.QueryRow(ctx, `
		INSERT INTO customer_addresses
			(id,identity_id,tenant_id,market_code,locale,label,address_line1,address_line2,
			 locality,region,postal_code,country_code,formatted_address,latitude,longitude,geocoder,geocoder_version)
		VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17)
		RETURNING id,label,address_line1,address_line2,locality,region,postal_code,country_code,
			formatted_address,latitude,longitude,COALESCE(geocoder,''),COALESCE(geocoder_version,''),
			is_default,created_at::text,updated_at::text
	`, id, actor.SubjectID, actor.TenantID, marketID, locale, input.Label, input.AddressLine1,
		input.AddressLine2, input.Locality, input.Region, input.PostalCode, input.CountryCode,
		formatted, latitude, longitude, provider, version).Scan(
		&out.ID, &out.Label, &out.AddressLine1, &out.AddressLine2, &out.Locality, &out.Region,
		&out.PostalCode, &out.CountryCode, &out.FormattedAddress, &out.Latitude, &out.Longitude,
		&out.Geocoder, &out.GeocoderVersion, &out.IsDefault, &out.CreatedAt, &out.UpdatedAt)
	if err != nil {
		return SavedAddress{}, fmt.Errorf("create saved address: %w", err)
	}
	return out, nil
}

func updateSavedAddressTx(ctx context.Context, tx pgx.Tx, actor Actor, marketID, locale, addressID string, input SavedAddressInput, geocoded *adapters.GeocodeResult) (SavedAddress, error) {
	formatted, latitude, longitude, provider, version := savedAddressGeocodeFields(input, geocoded)
	var out SavedAddress
	err := tx.QueryRow(ctx, `
		UPDATE customer_addresses SET label=$6,address_line1=$7,address_line2=$8,locality=$9,
			region=$10,postal_code=$11,country_code=$12,formatted_address=$13,latitude=$14,
			longitude=$15,geocoder=$16,geocoder_version=$17,updated_at=now()
		WHERE id=$1 AND identity_id=$2 AND tenant_id=$3 AND market_code=$4 AND locale=$5
		RETURNING id,label,address_line1,address_line2,locality,region,postal_code,country_code,
			formatted_address,latitude,longitude,COALESCE(geocoder,''),COALESCE(geocoder_version,''),
			is_default,created_at::text,updated_at::text
	`, addressID, actor.SubjectID, actor.TenantID, marketID, locale, input.Label, input.AddressLine1,
		input.AddressLine2, input.Locality, input.Region, input.PostalCode, input.CountryCode,
		formatted, latitude, longitude, provider, version).Scan(
		&out.ID, &out.Label, &out.AddressLine1, &out.AddressLine2, &out.Locality, &out.Region,
		&out.PostalCode, &out.CountryCode, &out.FormattedAddress, &out.Latitude, &out.Longitude,
		&out.Geocoder, &out.GeocoderVersion, &out.IsDefault, &out.CreatedAt, &out.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return SavedAddress{}, ErrAddressNotFound
	}
	return out, err
}
