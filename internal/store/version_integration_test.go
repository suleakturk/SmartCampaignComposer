//go:build integration

package store_test

import (
	"context"
	"testing"

	"smartcampaigncomposer/internal/store"
	"smartcampaigncomposer/internal/testutil/pgtest"
)

func TestVersions_AppliedFollowsTheDatabaseAndLatestTheBinary(t *testing.T) {
	ctx := context.Background()
	latest, err := store.LatestVersion(store.DatabaseSCC)
	if err != nil || latest < 3 {
		t.Fatalf("latest = %d, %v", latest, err)
	}
	if p, err := store.LatestVersion(store.DatabaseProvider); err != nil || p < 1 {
		t.Fatalf("provider latest = %d, %v", p, err)
	}

	// Unmigrated database: no goose table is 0, not an error.
	empty := pgtest.NewPool(t, pgtest.NewDatabase(t, ""))
	if v, err := store.AppliedVersion(ctx, empty); err != nil || v != 0 {
		t.Errorf("unmigrated: %d, %v", v, err)
	}

	pool := pgtest.NewMigratedPool(t)
	if v, err := store.AppliedVersion(ctx, pool); err != nil || v != latest {
		t.Errorf("migrated: %d, %v, want %d", v, err, latest)
	}

	// A rolled-back migration (is_applied = false) is not counted.
	if _, err := pool.Exec(ctx, `UPDATE goose_db_version SET is_applied = false WHERE version_id = $1`, latest); err != nil {
		t.Fatal(err)
	}
	if v, err := store.AppliedVersion(ctx, pool); err != nil || v >= latest {
		t.Errorf("after rollback: %d, %v", v, err)
	}
}
