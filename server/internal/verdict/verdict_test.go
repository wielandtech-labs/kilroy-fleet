// SPDX-License-Identifier: AGPL-3.0-or-later

package verdict

import (
	"fmt"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/wielandtech-labs/kilroy-fleet/server/internal/api"
)

func TestJudge(t *testing.T) {
	at := time.Date(2026, 3, 2, 12, 0, 0, 0, time.UTC)
	after, before := at.Add(time.Microsecond), at.Add(-time.Hour)
	here := Place{uuid.Max, uuid.Max}
	otherZone, otherVehicle := Place{here.VehicleID, uuid.Nil}, Place{uuid.Nil, here.ZoneID}
	plain, secure := &Tag{Place: &here}, &Tag{Place: &here, Secure: true}
	valid, used, late := Code{Valid: true}, Code{Valid: true, Used: true}, Code{Valid: true, OutOfOrder: true}

	for name, tt := range map[string]struct {
		facts Facts
		want  string
	}{
		"rule 1, missing":            {Facts{Method: "none", NoScanReason: "tag_missing"}, "unverified [tag_missing] []"},
		"rule 1, unreadable":         {Facts{Method: "none", NoScanReason: "tag_unreadable"}, "unverified [tag_unreadable] []"},
		"rule 1, no NFC":             {Facts{Method: "none", NoScanReason: "phone_no_nfc"}, "unverified [phone_no_nfc] []"},
		"rule 1, other":              {Facts{Method: "none", NoScanReason: "other"}, "unverified [other] []"},
		"rule 2, QR":                 {Facts{Method: "qr"}, "rejected [unknown_tag] []"},
		"rule 2, secure":             {Facts{Method: "nfc_secure"}, "rejected [unknown_tag] []"},
		"rule 3, other zone":         {Facts{Method: "qr", Tag: &Tag{Place: &otherZone}}, "rejected [wrong_zone] []"},
		"rule 3, other vehicle":      {Facts{Method: "qr", Tag: &Tag{Place: &otherVehicle}}, "rejected [wrong_zone] []"},
		"rule 3, in no zone":         {Facts{Method: "qr", Tag: &Tag{}}, "rejected [wrong_zone] []"},
		"rule 3, retired later":      {Facts{Method: "qr", Tag: &Tag{RetiredAt: &after}}, "rejected [wrong_zone] []"},
		"rule 4":                     {Facts{Method: "qr", Tag: &Tag{RetiredAt: &before}}, "rejected [retired_tag] []"},
		"rule 4, at the same moment": {Facts{Method: "qr", Tag: &Tag{RetiredAt: &at}}, "rejected [retired_tag] []"},
		"rule 5":                     {Facts{Method: "nfc_secure", Tag: secure}, "rejected [bad_code] []"},
		"rule 5, tag is not secure":  {Facts{Method: "nfc_secure", Tag: plain}, "rejected [bad_code] []"},
		"rule 6":                     {Facts{Method: "nfc_secure", Tag: secure, Code: used}, "rejected [replay] []"},
		"rule 7":                     {Facts{Method: "nfc_secure", Tag: secure, Code: valid}, "strong [] []"},
		"rule 7, retired later":      {Facts{Method: "nfc_secure", Tag: &Tag{&here, &after, true}, Code: valid}, "strong [] []"},
		"rule 8, QR":                 {Facts{Method: "qr", Tag: plain}, "basic [] []"},
		"rule 8, plain NFC":          {Facts{Method: "nfc_plain", Tag: plain}, "basic [] []"},
		"rule 8, retired later":      {Facts{Method: "qr", Tag: &Tag{&here, &after, false}}, "basic [] []"},

		"rules 3 and 5": {Facts{Method: "nfc_secure", Tag: &Tag{Place: &otherZone, Secure: true}}, "rejected [wrong_zone bad_code] []"},
		"rules 3 and 6": {Facts{Method: "nfc_secure", Tag: &Tag{Place: &otherZone, Secure: true}, Code: used}, "rejected [wrong_zone replay] []"},
		"rules 3 and 7": {Facts{Method: "nfc_secure", Tag: &Tag{Place: &otherZone, Secure: true}, Code: valid}, "rejected [wrong_zone] []"},
		"rules 4 and 5": {Facts{Method: "nfc_secure", Tag: &Tag{RetiredAt: &at, Secure: true}}, "rejected [retired_tag bad_code] []"},
		"rules 4 and 6": {Facts{Method: "nfc_secure", Tag: &Tag{RetiredAt: &at, Secure: true}, Code: used}, "rejected [retired_tag replay] []"},
		// Nothing is known about an invented read.
		"rules 5 and 6": {Facts{Method: "nfc_secure", Tag: secure, Code: Code{Used: true, OutOfOrder: true}}, "rejected [bad_code] []"},
		// A code does not matter to a plain scan.
		"rules 6 and 8": {Facts{Method: "nfc_plain", Tag: plain, Code: used}, "basic [] []"},

		"counter order":                {Facts{Method: "nfc_secure", Tag: secure, Code: late}, "strong [] [counter_order]"},
		"counter order, wrong zone":    {Facts{Method: "nfc_secure", Tag: &Tag{Place: &otherZone, Secure: true}, Code: late}, "rejected [wrong_zone] [counter_order]"},
		"clock ahead":                  {Facts{Method: "qr", Tag: plain, ClockError: -5*time.Minute - 1}, "basic [] [clock_skew]"},
		"clock behind":                 {Facts{Method: "qr", Tag: plain, ClockError: 5*time.Minute + 1}, "basic [] [clock_skew]"},
		"clock almost right":           {Facts{Method: "qr", Tag: plain, ClockError: 5 * time.Minute}, "basic [] []"},
		"clock almost right, ahead":    {Facts{Method: "qr", Tag: plain, ClockError: -5 * time.Minute}, "basic [] []"},
		"clock, no scan":               {Facts{Method: "none", NoScanReason: "other", ClockError: time.Hour}, "unverified [other] [clock_skew]"},
		"clock, unknown tag":           {Facts{Method: "qr", ClockError: time.Hour}, "rejected [unknown_tag] [clock_skew]"},
		"secure tag, by QR":            {Facts{Method: "qr", Tag: secure}, "basic [] [secure_tag_basic_scan]"},
		"secure tag, without a code":   {Facts{Method: "nfc_plain", Tag: secure}, "basic [] [secure_tag_basic_scan]"},
		"secure tag, wrong zone":       {Facts{Method: "qr", Tag: &Tag{Place: &otherZone, Secure: true}}, "rejected [wrong_zone] [secure_tag_basic_scan]"},
		"counter order and clock":      {Facts{Method: "nfc_secure", Tag: secure, Code: late, ClockError: time.Hour}, "strong [] [counter_order clock_skew]"},
		"clock and secure tag":         {Facts{Method: "qr", Tag: secure, ClockError: time.Hour}, "basic [] [clock_skew secure_tag_basic_scan]"},
		"replay with the clock wrong":  {Facts{Method: "nfc_secure", Tag: secure, Code: used, ClockError: time.Hour}, "rejected [replay] [clock_skew]"},
		"bad code, and all else wrong": {Facts{Method: "nfc_secure", Tag: &Tag{RetiredAt: &before, Secure: true}, ClockError: time.Hour}, "rejected [retired_tag bad_code] [clock_skew]"},
	} {
		tt.facts.At, tt.facts.Place = at, here
		v := Judge(tt.facts)
		if got := fmt.Sprint(v.Verdict, " ", v.Reasons, " ", v.Flags); got != tt.want {
			t.Errorf("%s: %s, want %s", name, got, tt.want)
		}
		if v.Reasons == nil || v.Flags == nil {
			t.Errorf("%s: a list is nil, which would be null in JSON", name)
		}
	}
}

func TestLevel(t *testing.T) {
	front, rear, cab := uuid.UUID{1}, uuid.UUID{2}, uuid.UUID{3}
	both := []uuid.UUID{front, rear}
	for name, tt := range map[string]struct {
		required []uuid.UUID
		scans    []ZoneVerdict
		want     api.ScanVerdict // empty for no level
	}{
		"all strong":              {both, []ZoneVerdict{{front, "strong"}, {rear, "strong"}}, "strong"},
		"basic is weaker":         {both, []ZoneVerdict{{front, "strong"}, {rear, "basic"}}, "basic"},
		"unverified is weaker":    {both, []ZoneVerdict{{front, "unverified"}, {rear, "basic"}}, "unverified"},
		"rejected is weakest":     {both, []ZoneVerdict{{front, "unverified"}, {rear, "rejected"}}, "rejected"},
		"zone without a scan":     {both, []ZoneVerdict{{front, "strong"}}, "unverified"},
		"no scans":                {both, nil, "unverified"},
		"rejected and no scan":    {both, []ZoneVerdict{{front, "rejected"}}, "rejected"},
		"best scan of a zone":     {[]uuid.UUID{front}, []ZoneVerdict{{front, "rejected"}, {front, "strong"}, {front, "unverified"}}, "strong"},
		"zone that needs no scan": {[]uuid.UUID{front}, []ZoneVerdict{{front, "strong"}, {cab, "rejected"}}, "strong"},
		"pending":                 {both, []ZoneVerdict{{front, "rejected"}, {rear, "pending"}}, "pending"},
		"pending anywhere":        {[]uuid.UUID{front}, []ZoneVerdict{{front, "strong"}, {cab, "pending"}}, "pending"},
		"nothing required":        {nil, []ZoneVerdict{{cab, "strong"}}, ""},
	} {
		var got api.ScanVerdict
		if level := Level(tt.required, tt.scans); level != nil {
			got = *level
		}
		if got != tt.want {
			t.Errorf("%s: %q, want %q", name, got, tt.want)
		}
	}
}
