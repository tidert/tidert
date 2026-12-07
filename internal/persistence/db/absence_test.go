package db

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"path/filepath"
	"reflect"
	"sync"
	"testing"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type probe struct {
	ID            string `gorm:"primaryKey"`
	TargetSession string `gorm:"index"`
	Note          string
}

func (probe) TableName() string { return "agent_msg_correlations" }

func filteredAndPlain(t *testing.T) (filtered, plain *gorm.DB) {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "t.db")
	filtered, err := Open(Options{Driver: DriverSQLite, DSN: dsn, MaxOpenConns: 8, LogLevel: "silent"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := filtered.AutoMigrate(&probe{}); err != nil {
		t.Fatal(err)
	}
	TrustAbsence(filtered)
	dialector, err := dialect(DriverSQLite, dsn)
	if err != nil {
		t.Fatal(err)
	}
	if plain, err = gorm.Open(dialector, &gorm.Config{Logger: filtered.Logger}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		for _, g := range []*gorm.DB{filtered, plain} {
			if s, err := g.DB(); err == nil {
				_ = s.Close()
			}
		}
	})
	return filtered, plain
}

func everyQuery(g *gorm.DB, sid string) []any {
	var out []any
	add := func(v any, tx *gorm.DB) {
		out = append(out, v, tx.RowsAffected, errors.Is(tx.Error, gorm.ErrRecordNotFound), tx.Error != nil)
	}
	var rows []probe
	add(&rows, g.Where("target_session = ?", sid).Order("id").Find(&rows))
	one := probe{Note: "kept"}
	add(&one, g.First(&one, "target_session = ?", sid))
	var taken probe
	add(&taken, g.Where(&probe{TargetSession: sid}).Take(&taken))
	var n int64
	add(&n, g.Model(&probe{}).Where("target_session = ? AND note <> ?", sid, "x").Count(&n))
	var ids []string
	add(&ids, g.Model(&probe{}).Where("target_session = ?", sid).Order("id").Pluck("id", &ids))
	var either []probe
	add(&either, g.Where("target_session = ? OR id = ?", sid, "p1").Order("id").Find(&either))
	var or2 []probe
	add(&or2, g.Where("target_session = ?", sid).Or("id = ?", "p2").Order("id").Find(&or2))
	var not []probe
	add(&not, g.Not("target_session = ?", sid).Order("id").Find(&not))
	var highest *string
	add(&highest, g.Model(&probe{}).Select("max(id)").Where("target_session = ?", sid).Scan(&highest))
	var mapped []map[string]any
	add(&mapped, g.Model(&probe{}).Where(map[string]any{"target_session": sid}).Order("id").Find(&mapped))
	var in []probe
	add(&in, g.Where("target_session IN ?", []string{sid, "s3"}).Order("id").Find(&in))
	return out
}

func TestAbsenceFilter_NeverChangesAnAnswer(t *testing.T) {
	for seed := range uint64(6) {
		t.Run(fmt.Sprint(seed), func(t *testing.T) {
			filtered, plain := filteredAndPlain(t)
			r := rand.New(rand.NewPCG(seed, 7))
			sid := func() string { return fmt.Sprintf("s%d", r.IntN(12)) }
			for step := range 150 {
				id := fmt.Sprintf("p%d", r.IntN(40))
				var err error
				switch op := r.IntN(13); op {
				case 0, 1:
					err = filtered.Clauses(clause.OnConflict{UpdateAll: true}).Create(&probe{ID: id, TargetSession: sid(), Note: "n"}).Error
				case 2:
					err = filtered.Clauses(clause.OnConflict{UpdateAll: true}).Create(&[]probe{{ID: id, TargetSession: sid()}, {ID: id + "b", TargetSession: sid()}}).Error
				case 3:
					err = filtered.Model(&probe{}).Where("id = ?", id).Update("target_session", sid()).Error
				case 4:
					err = filtered.Model(&probe{}).Where("id = ?", id).Updates(map[string]any{"TargetSession": sid(), "note": "m"}).Error
				case 5:
					err = filtered.Save(&probe{ID: id, TargetSession: sid()}).Error
				case 6:
					err = filtered.Model(&probe{ID: id}).Updates(probe{TargetSession: sid()}).Error
				case 7:
					err = filtered.Delete(&probe{}, "id = ?", id).Error
				case 8:
					err = filtered.Model(&probe{}).Clauses(clause.OnConflict{UpdateAll: true}).Create(map[string]any{"id": id, "target_session": sid(), "note": ""}).Error
				case 9:
					_ = filtered.Transaction(func(tx *gorm.DB) error {
						_ = tx.Clauses(clause.OnConflict{UpdateAll: true}).Create(&probe{ID: id, TargetSession: sid()}).Error
						if r.IntN(2) == 0 {
							return errors.New("rolled back")
						}
						return nil
					})
				case 10:
					err = filtered.Model(&probe{}).Where("id = ?", id).UpdateColumn("target_session", sid()).Error
				case 11:
					if step > 20 {
						err = filtered.Exec("UPDATE agent_msg_correlations SET target_session = ? WHERE id = ?", sid(), id).Error
					}
				case 12:
					if step > 135 {
						err = filtered.Model(&probe{}).Where("id = ?", id).Update("target_session", gorm.Expr("'s' || ?", r.IntN(12))).Error
					}
				}
				if err != nil {
					t.Fatalf("step %d: %v", step, err)
				}
				s := sid()
				got, want := everyQuery(filtered, s), everyQuery(plain, s)
				for i := range want {
					if !reflect.DeepEqual(got[i], want[i]) {
						t.Fatalf("step %d, session %s, answer %d of query %d: filtered %#v, plain %#v", step, s, i%4, i/4,
							reflect.Indirect(reflect.ValueOf(got[i])), reflect.Indirect(reflect.ValueOf(want[i])))
					}
				}
			}
		})
	}
}

func TestAbsenceFilter_AnAbsentIdReachesNoConnection(t *testing.T) {
	filtered, _ := filteredAndPlain(t)
	if err := filtered.Create(&probe{ID: "p1", TargetSession: "known"}).Error; err != nil {
		t.Fatal(err)
	}
	everyQuery(filtered, "absent")
	sqlDB, err := filtered.DB()
	if err != nil {
		t.Fatal(err)
	}
	if err := sqlDB.Close(); err != nil {
		t.Fatal(err)
	}
	var rows []probe
	if err := filtered.Where("target_session = ?", "absent").Find(&rows).Error; err != nil || len(rows) != 0 {
		t.Fatalf("an absent id is answered without the database: %v %v", rows, err)
	}
	var n int64
	if err := filtered.Model(&probe{}).Where("target_session = ?", "absent").Count(&n).Error; err != nil || n != 0 {
		t.Fatalf("an absent id is counted without the database: %d %v", n, err)
	}
	if tx := filtered.Model(&probe{}).Where("target_session = ? AND note IS NOT NULL", "absent").Update("note", nil); tx.Error != nil || tx.RowsAffected != 0 {
		t.Fatalf("an update of an absent id is settled without the database: %v", tx.Error)
	}
	if err := filtered.Where("target_session = ?", "known").Find(&rows).Error; err == nil {
		t.Fatal("a present id is read from the database")
	}
}

func TestAbsenceFilter_SeesConcurrentWrites(t *testing.T) {
	filtered, _ := filteredAndPlain(t)
	var wg sync.WaitGroup
	for w := range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range 40 {
				sid := fmt.Sprintf("w%d-%d", w, i)
				if err := filtered.Create(&probe{ID: sid, TargetSession: sid}).Error; err != nil {
					t.Error(err)
					return
				}
				var got probe
				if err := filtered.First(&got, "target_session = ?", sid).Error; err != nil {
					t.Errorf("%s was written and not found: %v", sid, err)
					return
				}
			}
		}()
	}
	wg.Wait()
}

func TestAbsent_AnswersOnlyWhatTheFilterCanProve(t *testing.T) {
	filtered, plain := filteredAndPlain(t)
	if Absent(plain, "agent_msg_correlations", "target_session", "s1") {
		t.Fatal("a connection without the filter proves nothing")
	}
	if Absent(filtered, "agent_msg_correlations", "note", "s1") || Absent(filtered, "unknown", "target_session", "s1") {
		t.Fatal("an untracked column proves nothing")
	}
	if !Absent(filtered.WithContext(context.Background()), "agent_msg_correlations", "target_session", "s1") {
		t.Fatal("an id no row carries is absent")
	}
	if err := filtered.Create(&probe{ID: "1", TargetSession: "s1"}).Error; err != nil {
		t.Fatal(err)
	}
	if Absent(filtered, "agent_msg_correlations", "target_session", "s1") {
		t.Fatal("an id a row now carries is no longer absent")
	}
}
