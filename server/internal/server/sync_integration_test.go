// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build integration

package server

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"

	"github.com/wielandtech-labs/kilroy-fleet/server/internal/access"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/api"
)

const syncPath = "/api/v1/sync/reference"

// phone keeps what it receives, as the driver app does.
type phone struct {
	*testing.T
	s       *Server
	actor   access.Actor
	cursor  string
	records map[uuid.UUID]any
}

func (y yard) phone() *phone {
	driver := y.admin
	driver.Roles = []api.Role{api.RoleDriver}
	return &phone{T: y.T, s: y.s, actor: driver, records: map[uuid.UUID]any{}}
}

func (p *phone) page() api.SyncReference {
	p.Helper()
	target := syncPath
	if p.cursor != "" {
		target += "?cursor=" + url.QueryEscape(p.cursor)
	}
	page := decode[api.SyncReference](p.T, send(p.T, p.s, p.actor, http.MethodGet, target, ""), http.StatusOK)
	p.cursor = page.Cursor
	if page.Reset {
		clear(p.records)
	}
	for _, r := range page.Sites {
		p.records[r.Id] = r
	}
	for _, r := range page.VehicleTypes {
		p.records[r.Id] = r
	}
	for _, r := range page.Vehicles {
		p.records[r.Id] = r
	}
	for _, r := range page.TemplateVersions {
		p.records[r.Id] = r
	}
	for _, r := range page.Tags {
		p.records[r.Id] = r
	}
	for _, id := range page.RemovedIds {
		delete(p.records, id)
	}
	return page
}

// sync gets every page, and returns how many there were.
func (p *phone) sync() int {
	p.Helper()
	for pages := 1; ; pages++ {
		if !p.page().More {
			return pages
		}
	}
}

func (p *phone) want(what string, records map[uuid.UUID]any) {
	p.Helper()
	p.sync()
	if !reflect.DeepEqual(p.records, records) {
		p.Errorf("%s: the phone has\n%+v\nwant\n%+v", what, p.records, records)
	}
	fresh := &phone{T: p.T, s: p.s, actor: p.actor, records: map[uuid.UUID]any{}}
	fresh.sync()
	if !reflect.DeepEqual(fresh.records, records) {
		p.Errorf("%s: a new phone has\n%+v\nwant\n%+v", what, fresh.records, records)
	}
}

// syncVehicle is what phones get for a vehicle without defects or inspections.
func syncVehicle(v api.Vehicle) api.SyncVehicle {
	return api.SyncVehicle{
		Id: v.Id, UnitNumber: v.UnitNumber, TypeId: v.TypeId, SiteId: v.SiteId, Vin: v.Vin, SerialNumber: v.SerialNumber, Plate: v.Plate,
		MeterUnit: v.MeterUnit, Status: v.Status, VehicleStatus: v.VehicleStatus, Hold: v.Hold, Warnings: v.Warnings,
		PendingDefects: []api.SyncDefect{}, UnreviewedDefects: []api.ReviewDefect{},
	}
}

func syncTag(tag api.Tag, v api.Vehicle, zone uuid.UUID) api.SyncTag {
	hash := sha256.Sum256([]byte(tag.PublicId))
	return api.SyncTag{Id: tag.Id, PublicIdSha256: hex.EncodeToString(hash[:]), VehicleId: v.Id, ZoneId: zone}
}

func TestSyncFollowsTheFleet(t *testing.T) {
	t.Parallel()
	s := newUserServer(t)
	y := newYard(t, s, newFleet(t, s))
	p := y.phone()
	want := map[uuid.UUID]any{y.site.Id: y.site, y.kind.Id: y.kind}
	p.want("before any vehicle", want)

	d := y.save(y.draft(y.kind, "pre_trip", nil), zones(newZone("Front", newComponent("Truck", allItems...)), newZone("Rear", newComponent("Doors"))))
	truck, spare := y.add("T-1", ""), y.add("T-2", "")
	want[truck.Id], want[spare.Id] = syncVehicle(truck), syncVehicle(spare)
	p.want("a draft is not for phones", want)
	first := y.publish(d)
	want[first.Id] = first
	p.want("the first version", want)

	second := y.publish(y.save(y.draft(y.kind, "pre_trip", &first.Id), zones(newZone("Front", newComponent("Truck", allItems...)))))
	delete(want, first.Id)
	want[second.Id] = second
	p.want("a newer version", want)
	post := y.publish(y.save(y.draft(y.kind, "post_trip", nil), zones(newZone("Front", newComponent("Truck", allItems...)))))
	want[post.Id] = post
	p.want("a version for another inspection type", want)

	tg := tagged{yard: y, front: second.Zones[0].Id, rear: post.Zones[0].Id}
	tags := tg.create(2)
	p.want("tags in no zone", want)
	tg.do(tags[0], "assign", place(truck, tg.front, ""))
	want[tags[0].Id] = syncTag(tags[0], truck, tg.front)
	p.want("a tag in a zone", want)
	tg.do(tags[0], "assign", place(spare, tg.rear, `,"move":true`))
	want[tags[0].Id] = syncTag(tags[0], spare, tg.rear)
	p.want("a moved tag", want)
	tg.do(tags[0], "replace", replacement(tags[1], ""))
	delete(want, tags[0].Id)
	want[tags[1].Id] = syncTag(tags[1], spare, tg.rear)
	p.want("a replaced tag", want)

	truck = y.change(truck, `{"plate":"ABC 123"}`)
	want[truck.Id] = syncVehicle(truck)
	y.site = decode[api.Site](t, send(t, s, y.admin, http.MethodPatch, sitesPath+"/"+y.site.Id.String(), `{"name":"South"}`), http.StatusOK)
	want[y.site.Id] = y.site
	y.kind = decode[api.VehicleType](t, send(t, s, y.admin, http.MethodPatch, typesPath+"/"+y.kind.Id.String(), `{"inspection_types":["pre_trip"]}`), http.StatusOK)
	want[y.kind.Id] = y.kind
	p.want("edits", want)

	closed := addSite(t, s, y.admin, "Closed")
	closed = decode[api.Site](t, send(t, s, y.admin, http.MethodPatch, sitesPath+"/"+closed.Id.String(), `{"status":"retired"}`), http.StatusOK)
	want[closed.Id] = closed
	p.want("a retired site stays", want)

	y.change(truck, `{"status":"retired"}`)
	delete(want, truck.Id)
	p.want("a retired vehicle", want)
	want[truck.Id] = syncVehicle(y.change(truck, `{"status":"active"}`))
	p.want("a reactivated vehicle", want)

	// Nothing new gives an empty page and the same cursor.
	before := p.cursor
	if page := p.page(); page.Reset || page.More || p.cursor != before || len(page.Vehicles)+len(page.Sites)+len(page.RemovedIds) != 0 {
		t.Errorf("without changes the answer is %+v", page)
	}
}

func TestSyncInPages(t *testing.T) {
	t.Parallel()
	s := newUserServer(t)
	y := newYard(t, s, newFleet(t, s))
	file := func(plate string) string {
		var csv strings.Builder
		csv.WriteString(csvHeaders)
		for i := range 1100 {
			fmt.Fprintf(&csv, "T-%d,Tractor,North,,SN-%d,%s,mi\n", i, i, plate)
		}
		return csv.String()
	}
	if rec := y.importCSV("", file("OLD")); rec.Code != http.StatusOK {
		t.Fatalf("import: %s", rec.Body)
	}
	p := y.phone()
	if first := p.page(); !first.Reset || !first.More {
		t.Fatalf("first page: reset %v, more %v", first.Reset, first.More)
	}
	// Every vehicle changes after the phone has only a part of them.
	if rec := y.importCSV("", file("NEW")); rec.Code != http.StatusOK {
		t.Fatalf("import: %s", rec.Body)
	}
	if page := p.page(); page.Reset {
		t.Error("the second page starts over")
	}
	p.sync()
	count := 0
	for record := range maps.Values(p.records) {
		if v, ok := record.(api.SyncVehicle); ok {
			count++
			if orEmpty(v.Plate) != "NEW" {
				t.Fatalf("%s has the plate %q", v.UnitNumber, orEmpty(v.Plate))
			}
		}
	}
	if count != 1100 {
		t.Errorf("the phone has %d vehicles, want 1100", count)
	}
}

// A change with an earlier revision must not become visible after a later one.
func TestSyncDuringChanges(t *testing.T) {
	t.Parallel()
	s := newUserServer(t)
	y := newYard(t, s, newFleet(t, s))
	p := y.phone()
	const writers, each = 8, 10
	var working sync.WaitGroup
	for w := range writers {
		working.Go(func() {
			for i := range each {
				rec := send(t, s, y.admin, http.MethodPost, vehiclesPath, y.body(fmt.Sprintf("T-%d-%d", w, i), ""))
				if rec.Code != http.StatusCreated {
					t.Errorf("add: %s", rec.Body)
				}
			}
		})
	}
	done := make(chan struct{})
	go func() { working.Wait(); close(done) }()
	for running := true; running; {
		select {
		case <-done:
			running = false
		default:
		}
		p.sync()
	}
	if got, want := len(p.records), writers*each+2; got != want {
		t.Errorf("the phone has %d records, want %d", got, want)
	}
}

func TestSyncStartsOver(t *testing.T) {
	t.Parallel()
	s := newUserServer(t)
	y, olga := newYard(t, s, newFleet(t, s)), newYard(t, s, newOtherFleet(t, s))
	y.add("T-1", "")
	p, other := y.phone(), olga.phone()
	p.sync()
	other.sync()
	epoch, _, _ := strings.Cut(p.cursor, ".")
	for _, cursor := range []string{other.cursor, epoch + ".999999", epoch + ".-1", epoch, "nonsense", ".", p.cursor + "x"} {
		p.records[newID()] = "left over"
		p.cursor = cursor
		if page := p.page(); !page.Reset || len(p.records) != 3 {
			t.Errorf("with the cursor %q: reset is %v and the phone has %d records", cursor, page.Reset, len(p.records))
		}
	}
}

// After a restore, the server hands out revisions again that phones have already seen.
func TestSyncAfterARestore(t *testing.T) {
	t.Parallel()
	s := newUserServer(t)
	y := newYard(t, s, newFleet(t, s))
	p := y.phone()
	p.sync()
	p.records[newID()] = "added after the backup"
	if _, err := s.Pool.Exec(t.Context(), "UPDATE orgs SET sync_epoch = gen_random_uuid()"); err != nil {
		t.Fatal(err)
	}
	truck := y.add("T-1", "")
	p.want("a phone from before the restore", map[uuid.UUID]any{y.site.Id: y.site, y.kind.Id: y.kind, truck.Id: syncVehicle(truck)})
}

func TestSyncOfAnotherOrg(t *testing.T) {
	t.Parallel()
	s := newUserServer(t)
	dana, olga := newYard(t, s, newFleet(t, s)), newYard(t, s, newOtherFleet(t, s))
	dana.add("T-1", "")
	hers := olga.add("T-1", "")
	p, own := dana.phone(), map[uuid.UUID]any{olga.site.Id: olga.site, olga.kind.Id: olga.kind, hers.Id: syncVehicle(hers)}
	p.sync()
	stranger := olga.phone()
	stranger.cursor = p.cursor
	stranger.want("Olga's phone with Dana's cursor", own)

	dana.change(dana.vehicles()[0], `{"status":"retired"}`)
	if page := stranger.page(); len(page.RemovedIds) != 0 {
		t.Errorf("Olga is told about %v", page.RemovedIds)
	}
}

func TestEveryRoleCanSync(t *testing.T) {
	t.Parallel()
	s := newUserServer(t)
	y := newYard(t, s, newFleet(t, s))
	for _, role := range []api.Role{api.RoleAdmin, api.RoleManager, api.RoleMechanic, api.RoleDriver} {
		p := y.phone()
		p.actor.Roles = []api.Role{role}
		if p.sync(); len(p.records) != 2 {
			t.Errorf("a %s gets %d records, want 2", role, len(p.records))
		}
	}
}

// TestSyncReferenceHoldsNoSecrets checks which fields there are. This checks what is in them.
func TestSyncOfSecureTagHoldsNoKey(t *testing.T) {
	t.Parallel()
	l := newSecureLane(t)
	l.asOwner("UPDATE tags SET uid = '\\x04de5f1eacc040' WHERE id = $1", l.tag.Id)
	body := strings.ToLower(send(t, l.s, l.phone().actor, http.MethodGet, syncPath, "").Body.String())
	if !strings.Contains(body, l.tag.Id.String()) {
		t.Fatal("the tag is not in the answer")
	}
	secrets := []string{l.tag.PublicId, "04de5f1eacc040", "bn5fhqzaqa==", strings.Repeat("5a", 32), "key_version", "read_key"}
	if i := slices.IndexFunc(secrets, func(secret string) bool { return strings.Contains(body, secret) }); i >= 0 {
		t.Errorf("the answer contains %q", secrets[i])
	}
}
