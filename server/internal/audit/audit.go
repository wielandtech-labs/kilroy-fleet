// SPDX-License-Identifier: AGPL-3.0-or-later

// Package audit records who changed what. Entries can be added but never changed.
package audit

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/wielandtech-labs/kilroy-fleet/server/internal/api"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/db"
)

// Actor is who made a change. Make one with User, or use CommandLine or System.
type Actor struct {
	kind string
	id   *uuid.UUID
}

// CommandLine is someone who runs kilroy commands on the server itself.
var CommandLine = Actor{kind: "command_line"}

// System is the server itself, in a job that nobody started.
var System = Actor{kind: "system"}

// User is a signed-in user.
func User(id uuid.UUID) Actor { return Actor{kind: "user", id: &id} }

// Entry describes one change.
type Entry struct {
	OrgID  uuid.UUID
	Actor  Actor
	Action string // one of api.AuditAction, so that the audit log can show it
	Target Target
	At     time.Time

	// Before and After are stored as JSON; leave one nil if there was nothing. Pass a
	// struct made for the log, never a whole record, so that a password, token, PIN,
	// key or signature cannot end up here when the record gains a field.
	Before, After any
}

// Target is the record that changed.
type Target struct {
	Kind string // one of api.AuditRecordKind
	ID   uuid.UUID
}

// Write adds an entry in the caller's transaction, so that a change and its entry are
// saved together or not at all.
func Write(ctx context.Context, tx pgx.Tx, e Entry) error {
	if !api.AuditAction(e.Action).Valid() || !api.AuditRecordKind(e.Target.Kind).Valid() {
		return fmt.Errorf("the API definition has no audit action %q or no record kind %q", e.Action, e.Target.Kind)
	}
	before, err := encode(e.Before)
	if err != nil {
		return err
	}
	after, err := encode(e.After)
	if err != nil {
		return err
	}
	id, err := uuid.NewV7()
	if err != nil {
		return err
	}
	err = db.New(tx).InsertAuditEntry(ctx, db.InsertAuditEntryParams{
		ID: id, OrgID: e.OrgID, At: e.At,
		ActorKind: e.Actor.kind, ActorID: e.Actor.id,
		Action: e.Action, TargetKind: e.Target.Kind, TargetID: e.Target.ID,
		Before: before, After: after,
	})
	if err != nil {
		return fmt.Errorf("write audit entry: %w", err)
	}
	return nil
}

func encode(value any) ([]byte, error) {
	if value == nil {
		return nil, nil
	}
	encoded, err := json.Marshal(value)
	if err != nil {
		return nil, fmt.Errorf("encode audit values: %w", err)
	}
	return encoded, nil
}
