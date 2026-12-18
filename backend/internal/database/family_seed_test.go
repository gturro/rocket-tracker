package database

import (
	"context"
	"testing"
)

func TestSeedRocketFamiliesAndTypes(t *testing.T) {
	ctx := context.Background()
	db, err := Open(ctx, ":memory:")
	if err != nil {
		t.Fatal(err)
	}

	defer db.Close()

	type rocket struct {
		id         int64
		name       string
		rocketType string
	}
	lookup := func(alias string) rocket {
		t.Helper()
		var r rocket
		err := db.QueryRowContext(ctx, `SELECT r.id, r.name, r.rocket_type
			FROM rocket_aliases a JOIN rockets r ON r.id = a.rocket_id
			JOIN providers p ON p.id = a.provider_id
			WHERE p.name = 'orbitalradar' AND a.alias = ?`, alias).Scan(&r.id, &r.name, &r.rocketType)
		if err != nil {
			t.Fatalf("lookup %q: %v", alias, err)
		}
		return r
	}

	for _, tc := range []struct {
		aliases    []string
		name, kind string
	}{
		{[]string{"Chang Zheng 2C", "Long March 2C", "Long March 4B"}, "Long March", "RT-001"},
		{[]string{"Long March 3B G3", "Long March 8A"}, "Long March", "RT-003"},
		{[]string{"Atlas V 401", "Atlas V 551", "Atlas II"}, "Atlas", "RT-001"},
		{[]string{"Atlas V 401 C", "Atlas V N22"}, "Atlas", "RT-003"},
		{[]string{"Falcon 9", "Falcon 9 FT5"}, "Falcon", "RT-002"},
		{[]string{"Kinetica 1", "Lijian-1"}, "Kinetica 1", "RT-007"},
		{[]string{"Minotaur-C 3210", "Taurus 3210"}, "Minotaur", "RT-007"},
		{[]string{"GSLV Mk III", "LVM3"}, "GSLV", "RT-003"},
		{[]string{"Long March 10A", "Chang Zheng 10A", "Long March 12A"}, "Long March", "RT-002"},
		{[]string{"Mir", "ADD TV2"}, "Mir", "RT-008"},
		{[]string{"KAIROS", "Kairos"}, "Kairos", "RT-008"},
		{[]string{"Firefly Alpha Block 2"}, "Firefly", "RT-001"},
	} {
		first := lookup(tc.aliases[0])
		for _, alias := range tc.aliases {
			got := lookup(alias)
			if got.id != first.id || got.name != tc.name || got.rocketType != tc.kind {
				t.Errorf("%q = %+v, want same ID as %q, family %q and type %q",
					alias, got, tc.aliases[0], tc.name, tc.kind)
			}
		}
	}
	if lookup("Long March 2C").id == lookup("Long March 3B G3").id {
		t.Error("different types in the same family were merged")
	}
	if lookup("Long March 2C").id == lookup("Electron").id {
		t.Error("different families with the same type were merged")
	}

	var count int
	err = db.QueryRowContext(ctx, `SELECT COUNT(*) FROM rockets r
		WHERE r.name = 'Atlas' AND r.rocket_type = 'RT-020'
		AND NOT EXISTS (SELECT 1 FROM rocket_aliases a WHERE a.rocket_id = r.id)`).Scan(&count)
	if err != nil || count != 1 {
		t.Errorf("unaliased Atlas type records = %d, want 1: %v", count, err)
	}
	err = db.QueryRowContext(ctx, `SELECT COUNT(*) FROM (
		SELECT name, rocket_type FROM rockets GROUP BY name, rocket_type HAVING COUNT(*) > 1
	)`).Scan(&count)
	if err != nil || count != 0 {
		t.Errorf("duplicate family/type records = %d: %v", count, err)
	}
}

func TestSeedRocketTypeEventAndTrajectoryData(t *testing.T) {
	ctx := context.Background()
	db, err := Open(ctx, ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	for _, tc := range []struct {
		id           string
		eventIndex   int
		offset       float64
		duration     float64
		rocketPoints int
	}{
		{"RT-001", 7, 78, 5, 13},
		{"RT-007", 4, 78, 5, 13},
		{"RT-015", 5, 78, 5, 13},
		{"RT-018", 5, 60, 5, 13},
		{"RT-020", 5, 510, 5, 13},
	} {
		t.Run(tc.id, func(t *testing.T) {
			var offset, duration float64
			var rocketPoints int
			err := db.QueryRowContext(ctx, `
				SELECT json_extract(events, '$[' || ? || '].offset_seconds'),
				       json_extract(events, '$[' || ? || '].duration_seconds'),
				       json_array_length(trajectory, '$.rocket')
				FROM rocket_types WHERE id = ?`, tc.eventIndex, tc.eventIndex, tc.id,
			).Scan(&offset, &duration, &rocketPoints)
			if err != nil {
				t.Fatal(err)
			}
			if offset != tc.offset || duration != tc.duration || rocketPoints != tc.rocketPoints {
				t.Errorf("got offset %v, duration %v, and %d rocket points; want %v, %v, and %d",
					offset, duration, rocketPoints, tc.offset, tc.duration, tc.rocketPoints)
			}
		})
	}
}

func TestSeedLiftoffEventDurations(t *testing.T) {
	ctx := context.Background()
	db, err := Open(ctx, ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	var count, incorrect int
	err = db.QueryRowContext(ctx, `
		SELECT COUNT(*),
		       SUM(json_extract(event.value, '$.duration_seconds') IS NOT 4)
		FROM rocket_types, json_each(rocket_types.events) AS event
		WHERE json_extract(event.value, '$.name') = 'Liftoff'`,
	).Scan(&count, &incorrect)
	if err != nil {
		t.Fatal(err)
	}
	if count == 0 || incorrect != 0 {
		t.Errorf("found %d Liftoff events with %d durations other than 4 seconds", count, incorrect)
	}
}
