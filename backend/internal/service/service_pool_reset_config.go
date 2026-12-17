package service

import (
	"crypto/sha256"
	"encoding/hex"
	"time"
)

type ServicePoolResetConfig struct {
	Enabled   bool   `json:"enabled"`
	ChannelID string `json:"channel_id"`
	Message   string `json:"message"`
}

type ServicePoolResetStatus struct {
	CheckedAt             *time.Time `json:"checked_at,omitempty"`
	Phase                 string     `json:"phase"`
	LastError             string     `json:"last_error,omitempty"`
	PendingUntil          *time.Time `json:"pending_until,omitempty"`
	CooldownUntil         *time.Time `json:"cooldown_until,omitempty"`
	LastResetAt           *time.Time `json:"last_reset_at,omitempty"`
	LastResetKind         string     `json:"last_reset_kind,omitempty"`
	AffectedSubscriptions int        `json:"affected_subscriptions"`
	NotificationState     string     `json:"notification_state,omitempty"`
}

type servicePoolResetState struct {
	Monitor     resetMonitorState      `json:"monitor"`
	LastResetAt time.Time              `json:"last_reset_at"`
	Status      ServicePoolResetStatus `json:"status"`
}

type servicePoolResetDecision struct {
	Key, Kind       string
	Observed, Total int
}

func servicePoolResetHash(value string) string {
	digest := sha256.Sum256([]byte(value))
	return hex.EncodeToString(digest[:])
}
