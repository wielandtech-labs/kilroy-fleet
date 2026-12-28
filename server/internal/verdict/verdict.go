// SPDX-License-Identifier: AGPL-3.0-or-later

// Package verdict applies the verdict rules in docs/CONTRACTS.md. It has no side effects, so
// the same facts always give the same verdict.
package verdict

import (
	"slices"
	"time"

	"github.com/google/uuid"

	"github.com/wielandtech-labs/kilroy-fleet/server/internal/api"
)

// Reason codes. A scan that the driver could not make has an api.NoScanReason instead.
const (
	UnknownTag = "unknown_tag"
	WrongZone  = "wrong_zone"
	RetiredTag = "retired_tag"
	BadCode    = "bad_code"
	Replay     = "replay"
)

// Flags.
const (
	CounterOrder       = "counter_order"
	ClockSkew          = "clock_skew"
	SecureTagBasicScan = "secure_tag_basic_scan"
)

const maxClockError = 5 * time.Minute

// Facts is all that a verdict depends on.
type Facts struct {
	Method       api.ScanMethod
	NoScanReason api.NoScanReason // for the method none
	At           time.Time        // of the scan, corrected for the phone's clock
	Place        Place            // that the driver was inspecting
	ClockError   time.Duration    // of the phone at sync, in either direction
	Tag          *Tag             // nil if the org has no such tag
	Code         Code
}

// Place is a zone of a vehicle.
type Place struct{ VehicleID, ZoneID uuid.UUID }

// Tag is the tag that a scan names, at the time of the scan.
type Tag struct {
	Place     *Place // nil if it was in no zone
	RetiredAt *time.Time
	Secure    bool // it can sign its reads
}

// Code is what the server found out about the signed code of a secure scan.
type Code struct {
	Valid bool
	// These two can only be true for a valid code. Nothing is known about when an invented
	// one was read.
	Used       bool // by another scan
	OutOfOrder bool // compared with scans of the same tag that were judged earlier
}

// Verdict is the outcome for one scan. The lists are never nil.
type Verdict struct {
	Verdict api.ScanVerdict
	Reasons []string // of every rule that applies, in the order of the rules
	Flags   []string
}

// Judge applies the rules in order. The first that applies sets the verdict.
func Judge(f Facts) Verdict {
	v := Verdict{Reasons: []string{}, Flags: flags(f)}
	apply := func(applies bool, verdict api.ScanVerdict, reason string) {
		if !applies {
			return
		}
		if v.Verdict == "" {
			v.Verdict = verdict
		}
		if reason != "" {
			v.Reasons = append(v.Reasons, reason)
		}
	}
	if f.Method == api.ScanMethodNone {
		apply(true, api.ScanVerdictUnverified, string(f.NoScanReason)) // rule 1
		return v
	}
	if f.Tag == nil {
		// Rule 2. Without a tag there is no zone and no key, so the other rules say nothing.
		apply(true, api.ScanVerdictRejected, UnknownTag)
		return v
	}
	tag, secure := *f.Tag, f.Method == api.ScanMethodNfcSecure
	retired := tag.Place == nil && tag.RetiredAt != nil && !f.At.Before(*tag.RetiredAt)
	apply(!retired && (tag.Place == nil || *tag.Place != f.Place), api.ScanVerdictRejected, WrongZone) // rule 3
	apply(retired, api.ScanVerdictRejected, RetiredTag)                                                // rule 4
	apply(secure && !f.Code.Valid, api.ScanVerdictRejected, BadCode)                                   // rule 5
	apply(secure && f.Code.Valid && f.Code.Used, api.ScanVerdictRejected, Replay)                      // rule 6
	apply(secure, api.ScanVerdictStrong, "")                                                           // rule 7
	apply(!secure, api.ScanVerdictBasic, "")                                                           // rule 8
	return v
}

func flags(f Facts) []string {
	found := []string{}
	secure := f.Method == api.ScanMethodNfcSecure
	if secure && f.Code.Valid && f.Code.OutOfOrder {
		found = append(found, CounterOrder)
	}
	if f.ClockError.Abs() > maxClockError {
		found = append(found, ClockSkew)
	}
	if !secure && f.Tag != nil && f.Tag.Secure {
		found = append(found, SecureTagBasicScan)
	}
	return found
}

// ZoneVerdict is the verdict of a scan of a zone.
type ZoneVerdict struct {
	ZoneID  uuid.UUID
	Verdict api.ScanVerdict
}

// Level returns the verification level of an inspection: the weakest verdict among the
// required zones. The best scan of a zone counts, and a zone without scans is unverified. It
// returns nil if no zone is required, because then there was nothing to verify.
func Level(required []uuid.UUID, scans []ZoneVerdict) *api.ScanVerdict {
	if len(required) == 0 {
		return nil
	}
	if slices.ContainsFunc(scans, func(s ZoneVerdict) bool { return s.Verdict == api.ScanVerdictPending }) {
		return new(api.ScanVerdictPending)
	}
	weakestFirst := []api.ScanVerdict{api.ScanVerdictRejected, api.ScanVerdictUnverified, api.ScanVerdictBasic, api.ScanVerdictStrong}
	best := map[uuid.UUID]int{}
	for _, s := range scans {
		rank := slices.Index(weakestFirst, s.Verdict)
		if known, ok := best[s.ZoneID]; !ok || rank > known {
			best[s.ZoneID] = rank
		}
	}
	level := len(weakestFirst) - 1
	for _, id := range required {
		rank, ok := best[id]
		if !ok {
			rank = slices.Index(weakestFirst, api.ScanVerdictUnverified)
		}
		level = min(level, rank)
	}
	return &weakestFirst[level]
}
