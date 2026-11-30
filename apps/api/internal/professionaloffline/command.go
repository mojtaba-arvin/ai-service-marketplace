package professionaloffline

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
)

const (
	MaxBatchCommands = 50
	MaxQueueCommands = 100
	MaxQueueBytes = 256 * 1024
	MaxCommandBytes = 8 * 1024
	MaxNoteBytes = 2 * 1024
	MaxChecklistItemBytes = 80
	MaxOrderIDBytes = 200
)

type CommandKind string

const (
	CommandChecklist CommandKind = "checklist"
	CommandNote CommandKind = "note"
	CommandStatusIntent CommandKind = "status_intent"
)

type SyncState string

const (
	StatePending SyncState = "pending"
	StateSynced SyncState = "synced"
	StateConflict SyncState = "conflict"
	StateRejected SyncState = "rejected"
)

var (
	ErrInvalidCommand = errors.New("invalid offline command")
	ErrQueueLimit = errors.New("offline queue limit exceeded")
	ErrIdempotencyConflict = errors.New("idempotency key reused with a different payload")
	ErrSessionRevoked = errors.New("authenticated session is no longer valid")
	ErrReassigned = errors.New("order is no longer assigned to this professional")
	ErrOfferExpired = errors.New("offer has expired")
	ErrStaleOrder = errors.New("order state is stale")
	ErrUnauthorized = errors.New("command is not authorized")
	ErrFinancialAction = errors.New("financial actions cannot be replayed offline")
	ErrSafetyAction = errors.New("safety-critical actions cannot be replayed offline")
	ErrDependencyNotSynced = errors.New("command dependency has not synchronized")
)

var (
	emailPattern = regexp.MustCompile("(?i)\\b[^\\s@]+@[^\\s@]+\\.[^\\s@]+\\b")
	urlPattern = regexp.MustCompile("(?i)\\bhttps?://")
	digitRunPattern = regexp.MustCompile("[0-9][0-9 ./()+-]{6,}[0-9]")
)

var forbiddenNoteTerms = []string{
	"bearer", "authorization", "access token", "refresh token", "password", "passwd", "secret", "api key", "apikey",
	"payment", "refund", "payout", "settlement", "bank account", "credit card", "debit card", "cvv", "iban",
	"sos", "emergency", "safety incident", "dispute", "evidence", "passport", "national id", "identity document",
}

func validateNote(note string) bool {
	if strings.TrimSpace(note) == "" || len(note) > MaxNoteBytes || emailPattern.MatchString(note) || urlPattern.MatchString(note) || digitRunPattern.MatchString(note) {
		return false
	}
	lower := strings.ToLower(note)
	for _, term := range forbiddenNoteTerms {
		if strings.Contains(lower, term) {
			return false
		}
	}
	return true
}

// Command is a closed, data-minimized offline intent. It deliberately has no
// fields for credentials, payment data, evidence bytes/references, tenant IDs,
// provider IDs, offer acceptance, completion approval, disputes or safety actions.
// Assignment and offer IDs are preconditions from an online snapshot, never authority.
type Command struct {
	IdempotencyKey string `json:"idempotency_key"`
	OrderID string `json:"order_id"`
	AssignmentID string `json:"assignment_id"`
	OfferID string `json:"offer_id"`
	Kind CommandKind `json:"kind"`
	CreatedAt time.Time `json:"created_at"`
	Sequence uint64 `json:"sequence"`
	DependsOn string `json:"depends_on,omitempty"`
	ChecklistItem string `json:"checklist_item,omitempty"`
	Checked *bool `json:"checked,omitempty"`
	Note string `json:"note,omitempty"`
	TargetStatus string `json:"target_status,omitempty"`
}

type Principal struct {
	IdentityID string
	TenantID string
	SessionID string
}

type CommandResult struct {
	IdempotencyKey string `json:"idempotency_key"`
	State SyncState `json:"state"`
	Code string `json:"code,omitempty"`
	Result json.RawMessage `json:"result,omitempty"`
}

func NewIdempotencyKey() (string, error) {
	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", fmt.Errorf("generate offline idempotency key: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(raw[:]), nil
}

func ValidateCommand(c Command) error {
	if len(c.IdempotencyKey) < 40 || len(c.IdempotencyKey) > 64 || c.OrderID == "" || len(c.OrderID) > MaxOrderIDBytes ||
		strings.TrimSpace(c.OrderID) != c.OrderID || c.AssignmentID == "" || len(c.AssignmentID) > MaxOrderIDBytes ||
		c.OfferID == "" || len(c.OfferID) > MaxOrderIDBytes || c.Sequence == 0 || c.CreatedAt.IsZero() {
		return ErrInvalidCommand
	}
	decodedKey, err := base64.RawURLEncoding.DecodeString(c.IdempotencyKey)
	if err != nil || len(decodedKey) != 32 {
		return ErrInvalidCommand
	}
	if len(c.DependsOn) > 64 || c.DependsOn == c.IdempotencyKey {
		return ErrInvalidCommand
	}
	if c.DependsOn != "" {
		decodedDependency, decodeErr := base64.RawURLEncoding.DecodeString(c.DependsOn)
		if decodeErr != nil || len(decodedDependency) != 32 {
			return ErrInvalidCommand
		}
	}
	switch c.Kind {
	case CommandChecklist:
		if c.ChecklistItem == "" || len(c.ChecklistItem) > MaxChecklistItemBytes || strings.TrimSpace(c.ChecklistItem) != c.ChecklistItem || c.Checked == nil || c.Note != "" || c.TargetStatus != "" {
			return ErrInvalidCommand
		}
	case CommandNote:
		if !validateNote(c.Note) || c.ChecklistItem != "" || c.Checked != nil || c.TargetStatus != "" {
			return ErrInvalidCommand
		}
	case CommandStatusIntent:
		if c.TargetStatus != "in_progress" || c.ChecklistItem != "" || c.Checked != nil || c.Note != "" {
			return ErrInvalidCommand
		}
	default:
		return ErrInvalidCommand
	}
	encoded, err := json.Marshal(c)
	if err != nil || len(encoded) > MaxCommandBytes {
		return ErrInvalidCommand
	}
	return nil
}

func ValidateBatch(commands []Command) error {
	return validateCommands(commands, MaxBatchCommands)
}

func ValidateQueue(commands []Command) error {
	return validateCommands(commands, MaxQueueCommands)
}

func validateCommands(commands []Command, maxCount int) error {
	if len(commands) == 0 || len(commands) > maxCount {
		return ErrQueueLimit
	}
	keys := make(map[string]struct{}, len(commands))
	lastSequence := make(map[string]uint64)
	positions := make(map[string]int, len(commands))
	for i, c := range commands {
		if err := ValidateCommand(c); err != nil {
			return err
		}
		if _, exists := keys[c.IdempotencyKey]; exists {
			return ErrInvalidCommand
		}
		keys[c.IdempotencyKey] = struct{}{}
		positions[c.IdempotencyKey] = i
		if previous := lastSequence[c.OrderID]; previous != 0 && c.Sequence <= previous {
			return ErrInvalidCommand
		}
		lastSequence[c.OrderID] = c.Sequence
	}
	for i, c := range commands {
		if c.DependsOn == "" {
			continue
		}
		if position, inBatch := positions[c.DependsOn]; inBatch && position >= i {
			return ErrInvalidCommand
		}
	}
	encoded, err := json.Marshal(commands)
	if err != nil || len(encoded) > MaxQueueBytes {
		return ErrQueueLimit
	}
	return nil
}

func PayloadHash(c Command) (string, error) {
	c.IdempotencyKey = ""
	encoded, err := json.Marshal(c)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(encoded)
	return hex.EncodeToString(sum[:]), nil
}
