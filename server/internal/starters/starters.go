// SPDX-License-Identifier: AGPL-3.0-or-later

// Package starters holds templates for common vehicle types that a new fleet can start from.
package starters

import (
	"bytes"
	"context"
	"embed"
	"fmt"
	"slices"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"go.yaml.in/yaml/v3"

	"github.com/wielandtech-labs/kilroy-fleet/server/internal/access"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/api"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/audit"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/clock"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/db"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/fleet"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/templates"
)

// One file per starter, named after it. schema.json describes them.
//
//go:embed files/*.yaml
var files embed.FS

// all lists the starters in the order that a new org gets them.
var all = []api.StarterName{api.StarterNameTractor, api.StarterNameTrailer, api.StarterNameStraightTruck, api.StarterNameBus, api.StarterNameConcreteMixer}

// starter is the content of one file.
type starter struct {
	Version            int                  `yaml:"version"`
	Name               string               `yaml:"name"`
	RuleSet            api.RuleSet          `yaml:"rule_set"`
	InspectionTypes    []api.InspectionType `yaml:"inspection_types"`
	CanTow             bool                 `yaml:"can_tow"`
	CanBeTowed         bool                 `yaml:"can_be_towed"`
	NotApplicableItems []struct {
		Item   api.FmcsaItem `yaml:"item"`
		Reason string        `yaml:"reason"`
	} `yaml:"not_applicable_items"`
	Zones []struct {
		Name       string      `yaml:"name"`
		Components []component `yaml:"components"`
	} `yaml:"zones"`
}

type component struct {
	Name               string               `yaml:"name"`
	Instructions       string               `yaml:"instructions"`
	DefaultSeverity    api.DefectSeverity   `yaml:"default_severity"`
	DefectNeedsPhoto   bool                 `yaml:"defect_needs_photo"`
	AllowNotApplicable bool                 `yaml:"allow_not_applicable"`
	FMCSAItems         []string             `yaml:"fmcsa_items"`
	InspectionTypes    []api.InspectionType `yaml:"inspection_types"` // empty means all
}

func read(name api.StarterName) (starter, error) {
	file, err := files.ReadFile("files/" + string(name) + ".yaml")
	if err != nil {
		return starter{}, err
	}
	var s starter
	decoder := yaml.NewDecoder(bytes.NewReader(file))
	decoder.KnownFields(true)
	if err := decoder.Decode(&s); err != nil {
		return starter{}, fmt.Errorf("read starter %s: %w", name, err)
	}
	return s, nil
}

// content returns the template for one inspection type, without IDs. Every zone needs a scan.
func (s starter) content(inspection api.InspectionType) templates.Content {
	var c templates.Content
	for _, n := range s.NotApplicableItems {
		c.NotApplicable = append(c.NotApplicable, templates.NotApplicable{Item: n.Item, Reason: n.Reason})
	}
	for _, z := range s.Zones {
		zone := templates.Zone{Name: z.Name, RequiresScan: true, Components: []templates.Component{}}
		for _, part := range z.Components {
			if len(part.InspectionTypes) > 0 && !slices.Contains(part.InspectionTypes, inspection) {
				continue
			}
			answers := []string{string(api.AnswerResultOk), string(api.AnswerResultDefect)}
			if part.AllowNotApplicable {
				answers = append(answers, string(api.AnswerResultNotApplicable))
			}
			zone.Components = append(zone.Components, templates.Component{
				Name: part.Name, Instructions: part.Instructions, AllowedAnswers: answers,
				DefectNeedsPhoto: part.DefectNeedsPhoto, DefaultSeverity: part.DefaultSeverity, FMCSAItems: part.FMCSAItems,
			})
		}
		c.Zones = append(c.Zones, zone)
	}
	return c
}

// Store adds starters to organizations.
type Store struct {
	pool      *pgxpool.Pool
	fleet     fleet.Store
	templates templates.Store
}

// New returns a Store.
func New(pool *pgxpool.Pool, c clock.Clock) Store {
	return Store{pool, fleet.Store{Pool: pool, Clock: c}, templates.Store{Pool: pool, Clock: c}}
}

// Import adds the drafts of one starter to the actor's org. They go to the vehicle type with
// the starter's name, which is created if there is none. Inspection types that already have a
// draft or a version keep it, so a repeated import adds nothing.
func (s Store) Import(ctx context.Context, actor access.Actor, name api.StarterName) (fleet.Type, []templates.Draft, error) {
	var kind fleet.Type
	var drafts []templates.Draft
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if err := db.New(tx).LockOrg(ctx, actor.OrgID); err != nil {
			return err
		}
		var err error
		kind, drafts, err = s.add(ctx, tx, actor.OrgID, audit.User(actor.UserID), name)
		return err
	})
	return kind, drafts, err
}

// ImportAll returns a function that adds every starter to a new org.
func (s Store) ImportAll(ctx context.Context) func(pgx.Tx, uuid.UUID) error {
	return func(tx pgx.Tx, orgID uuid.UUID) error {
		for _, name := range all {
			if _, _, err := s.add(ctx, tx, orgID, audit.CommandLine, name); err != nil {
				return err
			}
		}
		return nil
	}
}

func (s Store) add(ctx context.Context, tx pgx.Tx, orgID uuid.UUID, by audit.Actor, name api.StarterName) (fleet.Type, []templates.Draft, error) {
	file, err := read(name)
	if err != nil {
		return fleet.Type{}, nil, err
	}
	kind, err := s.fleet.FindOrCreateType(ctx, tx, orgID, by, api.NewVehicleType{
		Name: file.Name, InspectionTypes: file.InspectionTypes, RuleSet: file.RuleSet, CanTow: &file.CanTow, CanBeTowed: &file.CanBeTowed,
	})
	if err != nil {
		return fleet.Type{}, nil, err
	}
	var drafts []templates.Draft
	for _, inspection := range file.InspectionTypes {
		from := templates.Starter{Name: string(name), Version: file.Version}
		draft, err := s.templates.AddStarter(ctx, tx, orgID, by, kind.ID, inspection, from, file.content(inspection))
		if err != nil {
			return fleet.Type{}, nil, err
		}
		if draft != nil {
			drafts = append(drafts, *draft)
		}
	}
	return kind, drafts, nil
}
