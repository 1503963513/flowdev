package auth

import (
	"context"
	"testing"
)

func TestPostgresDiskMonitorWritesAdminInboxOncePerThreshold(t *testing.T) {
	ctx := context.Background()
	store, admin, users, _ := setupProjectFixture(t)
	config := testDiskConfig()
	available := uint64(150)
	monitor := newDiskMonitor(config, store.NotifySystemAdmins,
		func(string) (uint64, uint64, error) { return available, 1000, nil },
		func(string, ...any) {},
	)

	monitor.check(ctx)
	monitor.check(ctx)
	warnings := notificationsOfKind(allNotifications(t, store, admin.User.ID).Items, "system.disk_low")
	if len(warnings) != 1 || warnings[0].Title != "磁盘空间不足" || warnings[0].Accessible != true {
		t.Fatalf("warning inbox entries: %+v", warnings)
	}
	if got := allNotifications(t, store, users["alice"].ID).Total; got != 0 {
		t.Fatalf("regular member received disk alert: %d", got)
	}

	available = 50
	monitor.check(ctx)
	monitor.check(ctx)
	critical := notificationsOfKind(allNotifications(t, store, admin.User.ID).Items, "system.disk_critical")
	if len(critical) != 1 || critical[0].Title != "磁盘空间严重不足" || critical[0].Accessible != true {
		t.Fatalf("critical inbox entries: %+v", critical)
	}
	if monitor.level != diskSpaceCritical {
		t.Fatalf("monitor level = %s", monitor.level)
	}
}
