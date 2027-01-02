package integration

import (
	"context"
	"database/sql/driver"
	"encoding/hex"
	"fmt"
	"testing"

	"github.com/mhdaslam790/kiln/migrate"
	"github.com/mhdaslam790/kiln/orm"
	"github.com/mhdaslam790/kiln/schema"
)

type PkID [16]byte

func (u PkID) Value() (driver.Value, error) { return hex.EncodeToString(u[:]), nil }
func (u *PkID) Scan(src any) error {
	var s string
	switch x := src.(type) {
	case string:
		s = x
	case []byte:
		s = string(x)
	default:
		return fmt.Errorf("PkID: %T", src)
	}
	b, err := hex.DecodeString(s)
	if err != nil {
		return err
	}
	copy(u[:], b)
	return nil
}

type PkTeam struct {
	ID      int32
	Members []PkMember `fk:"team_id"`
}
type PkMember struct {
	ID     int64
	TeamID *int32
	Team   *PkTeam
}
type PkCountry struct {
	Code   string   `db:"code,primary"`
	Cities []PkCity `fk:"country_code"`
}
type PkCity struct {
	ID          int64
	CountryCode string
	Country     *PkCountry `ref:"country_code"`
}
type PkDoc struct {
	ID    PkID     `db:"id,primary"`
	Tags  []PkTag  `m2m:"pk_doc_tags,doc_id,tag_id"`
	Notes []PkNote `fk:"doc_id"`
}
type PkTag struct {
	ID   PkID `db:"id,primary"`
	Name string
}
type PkNote struct {
	ID    int64
	DocID PkID
}

// Preload matches keys of every type: int32 keys with *int32 foreign keys
// (a nil one leaves the parent nil), string keys, and a [16]byte key type
// with Scan/Value, also through a join table.
func TestPreloadKeyTypes(t *testing.T) {
	forEach(t, func(t *testing.T, db *orm.DB) {
		ctx := context.Background()
		mig := migrate.Migration{Version: 20990125000001, Name: "pk",
			Up: func(s *schema.Schema) {
				s.CreateTable("pk_teams", func(t *schema.Table) { t.ID("id") })
				s.CreateTable("pk_members", func(t *schema.Table) {
					t.ID("id")
					t.Int("team_id")
					t.BigInt("owner")
				})
				s.CreateTable("pk_countries", func(t *schema.Table) { t.String("code", schema.Primary(), schema.Limit(8)) })
				s.CreateTable("pk_cities", func(t *schema.Table) {
					t.ID("id")
					t.String("country_code", schema.Limit(8))
				})
				s.CreateTable("pk_docs", func(t *schema.Table) { t.String("id", schema.Primary(), schema.Limit(32)) })
				s.CreateTable("pk_tags", func(t *schema.Table) {
					t.String("id", schema.Primary(), schema.Limit(32))
					t.String("name")
				})
				s.CreateTable("pk_doc_tags", func(t *schema.Table) {
					t.String("doc_id", schema.Limit(32))
					t.String("tag_id", schema.Limit(32))
				})
				s.CreateTable("pk_notes", func(t *schema.Table) {
					t.ID("id")
					t.String("doc_id", schema.Limit(32))
				})
			},
			Down: func(s *schema.Schema) {
				for _, n := range []string{"pk_notes", "pk_doc_tags", "pk_tags", "pk_docs", "pk_cities", "pk_countries", "pk_members", "pk_teams"} {
					s.DropTable(n)
				}
			},
		}
		m := migrate.New(db, append(migrations(), mig))
		_, err := m.Up(ctx)
		must(t, err)
		t.Cleanup(func() { _, _ = m.Down(ctx, 1) })

		tm := PkTeam{}
		must(t, db.Insert(ctx, &tm))
		tid := tm.ID
		must(t, db.Insert(ctx, &PkMember{TeamID: &tid}))
		must(t, db.Insert(ctx, &PkMember{}))
		teams, _ := orm.For[PkTeam](db).FindAll(ctx)
		err = orm.For[PkTeam](db).PreloadAll(ctx, teams, "Members")
		must(t, err)
		if len(teams[0].Members) != 1 || *teams[0].Members[0].TeamID != tid {
			t.Fatalf("int32 has-many: %+v", teams[0].Members)
		}
		ms, _ := orm.For[PkMember](db).FindAll(ctx)
		err = orm.For[PkMember](db).PreloadAll(ctx, ms, "Team")
		must(t, err)
		if ms[0].Team == nil || ms[0].Team.ID != tid || ms[1].Team != nil {
			t.Fatalf("belongs-to through *int32: %+v, %+v", ms[0].Team, ms[1].Team)
		}

		must(t, db.Insert(ctx, &PkCountry{Code: "NL"}))
		must(t, db.Insert(ctx, &PkCity{CountryCode: "NL"}))
		must(t, db.Insert(ctx, &PkCity{CountryCode: "nl"}))
		cs, _ := orm.For[PkCountry](db).FindAll(ctx)
		err = orm.For[PkCountry](db).PreloadAll(ctx, cs, "Cities")
		must(t, err)
		if len(cs[0].Cities) != 1 || cs[0].Cities[0].CountryCode != "NL" {
			t.Fatalf("string has-many: %+v", cs[0].Cities)
		}
		cities, _ := orm.For[PkCity](db).FindAll(ctx)
		err = orm.For[PkCity](db).PreloadAll(ctx, cities, "Country")
		must(t, err)
		// MySQL's case-insensitive match reads "nl" too; it isn't "NL".
		if cities[0].Country == nil || cities[0].Country.Code != "NL" || cities[1].Country != nil {
			t.Fatalf("string belongs-to: %+v, %+v", cities[0].Country, cities[1].Country)
		}

		d := PkDoc{ID: PkID{1, 2, 3}}
		tg := PkTag{ID: PkID{9, 9}, Name: "x"}
		must(t, db.Insert(ctx, &d))
		must(t, db.Insert(ctx, &tg))
		must(t, db.Insert(ctx, &PkNote{DocID: d.ID}))
		err = orm.For[PkDoc](db).Link(ctx, &d, "Tags", &tg)
		must(t, err)
		docs, _ := orm.For[PkDoc](db).FindAll(ctx)
		err = orm.For[PkDoc](db).PreloadAll(ctx, docs, "Tags", "Notes")
		must(t, err)
		if len(docs) != 1 || len(docs[0].Tags) != 1 || docs[0].Tags[0].ID != tg.ID || len(docs[0].Notes) != 1 {
			t.Fatalf("[16]byte keys: %+v", docs)
		}
	})
}
