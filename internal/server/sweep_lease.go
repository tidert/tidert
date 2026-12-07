package server

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"time"

	"gorm.io/gorm/clause"
)

// sweepLease makes a timed sweep run on one machine at a time when several serve FluxRT: two machines must
// never send a customer the same payment reminder twice, bill a call twice, or reconcile a payment twice. The
// machine holding the lease renews it at each turn; if it stops, another takes the sweep over once the lease
// runs out.
type sweepLease struct {
	Name   string    `gorm:"primaryKey;size:64"`
	Holder string    `gorm:"size:160;not null"`
	Until  time.Time `gorm:"not null"`
}

func (sweepLease) TableName() string { return "sweep_leases" }

// instanceID names this running server among the others.
var instanceID = func() string {
	host, _ := os.Hostname()
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	return fmt.Sprintf("%s-%d-%s", host, os.Getpid(), hex.EncodeToString(b))
}()

// leads says whether this machine runs the sweep name now, taking or renewing its lease for ttl (a few times the
// sweep's period, so the holder keeps it). Without a database, or if the lease cannot be read, it runs: one machine
// alone behaves as before.
func (d *Daemon) leads(ctx context.Context, name string, ttl time.Duration) bool {
	if d.gdb == nil {
		return true
	}
	if !d.gdb.Migrator().HasTable(&sweepLease{}) && d.gdb.AutoMigrate(&sweepLease{}) != nil {
		return true
	}
	now := time.Now().UTC()
	res := d.gdb.WithContext(ctx).Model(&sweepLease{}).
		Where("name = ? AND (holder = ? OR until < ?)", name, instanceID, now).
		Updates(map[string]any{"holder": instanceID, "until": now.Add(ttl)})
	if res.Error != nil {
		if d.logger != nil {
			d.logger.Warn("sweep lease not read: running here", "sweep", name, "err", res.Error)
		}
		return true
	}
	if res.RowsAffected == 1 {
		return true
	}
	ins := d.gdb.WithContext(ctx).Clauses(clause.OnConflict{DoNothing: true}).Create(&sweepLease{Name: name, Holder: instanceID, Until: now.Add(ttl)})
	return ins.Error == nil && ins.RowsAffected == 1
}
