package main

import (
	"testing"
	"time"
)

func userFilterFixture(t *testing.T) *jellyfinClient {
	t.Helper()
	played := func(id string) []jellyfinItem {
		return []jellyfinItem{{ID: id, Name: id, Type: "Movie", UserData: jellyfinUserData{Played: true}}}
	}
	return newFakeJellyfin(t, fakeJellyfinConfig{
		users: []jellyfinUser{{ID: "ua", Name: "A"}, {ID: "ub", Name: "B"}, {ID: "uc", Name: "C"}},
		itemsByUser: map[string][]jellyfinItem{
			"ua": played("by-a"), "ub": played("by-b"), "uc": played("by-c"),
		},
	})
}

func playedIDs(items []jellyfinItem) map[string]bool {
	ids := map[string]bool{}
	for _, it := range items {
		ids[it.ID] = true
	}
	return ids
}

func TestCurrentlyPlayedItems_OnlyConfiguredUsersCount(t *testing.T) {
	sw := &sweeper{jellyfin: userFilterFixture(t), jellyfinUsers: []string{"a", "UB"}, log: testLogger(t)}

	items, err := sw.currentlyPlayedItems()
	if err != nil {
		t.Fatal(err)
	}
	ids := playedIDs(items)
	if !ids["by-a"] || !ids["by-b"] || ids["by-c"] || len(ids) != 2 {
		t.Fatalf("expected only A's and B's items, got %v", ids)
	}
}

func TestCurrentlyPlayedItems_MatchesByUserID(t *testing.T) {
	sw := &sweeper{jellyfin: userFilterFixture(t), jellyfinUsers: []string{"uc"}, log: testLogger(t)}

	items, err := sw.currentlyPlayedItems()
	if err != nil {
		t.Fatal(err)
	}
	if ids := playedIDs(items); !ids["by-c"] || len(ids) != 1 {
		t.Fatalf("expected only C's item, got %v", ids)
	}
}

func TestCurrentlyPlayedItems_NoFilterMeansAllUsers(t *testing.T) {
	sw := &sweeper{jellyfin: userFilterFixture(t), log: testLogger(t)}

	items, err := sw.currentlyPlayedItems()
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 3 {
		t.Fatalf("expected all 3 users' items, got %d", len(items))
	}
}

func TestCurrentlyPlayedItems_UnknownUsersOnlyErrors(t *testing.T) {
	sw := &sweeper{jellyfin: userFilterFixture(t), jellyfinUsers: []string{"nobody"}, log: testLogger(t)}

	if _, err := sw.currentlyPlayedItems(); err == nil {
		t.Fatal("expected an error rather than a fallback to all users")
	}
}

// An item played by several users takes the latest LastPlayedDate among
// the counted users only: excluded C's newer play can't shadow A's and B's.
func TestCurrentlyPlayedItems_LatestDateAmongCountedUsers(t *testing.T) {
	now := time.Now().UTC()
	shared := func(ago time.Duration) []jellyfinItem {
		return []jellyfinItem{{ID: "shared", Name: "shared", Type: "Movie", UserData: playedAt(now.Add(-ago))}}
	}
	jf := newFakeJellyfin(t, fakeJellyfinConfig{
		users: []jellyfinUser{{ID: "ua", Name: "A"}, {ID: "ub", Name: "B"}, {ID: "uc", Name: "C"}},
		itemsByUser: map[string][]jellyfinItem{
			"ua": shared(48 * time.Hour), "ub": shared(24 * time.Hour), "uc": shared(1 * time.Hour),
		},
	})

	lastPlayed := func(users []string) time.Time {
		t.Helper()
		sw := &sweeper{jellyfin: jf, jellyfinUsers: users, log: testLogger(t)}
		items, err := sw.currentlyPlayedItems()
		if err != nil {
			t.Fatal(err)
		}
		if len(items) != 1 || items[0].UserData.LastPlayedDate == nil {
			t.Fatalf("expected one dated item, got %+v", items)
		}
		return *items[0].UserData.LastPlayedDate
	}

	if got := lastPlayed([]string{"a", "b"}); !got.Equal(now.Add(-24 * time.Hour)) {
		t.Fatalf("expected B's date (latest of A and B), got %v", got)
	}
	if got := lastPlayed(nil); !got.Equal(now.Add(-1 * time.Hour)) {
		t.Fatalf("no filter should take C's latest date, got %v", got)
	}
}

func TestParseUserList(t *testing.T) {
	got := parseUserList(" A, ,b ,, C ")
	if len(got) != 3 || got[0] != "A" || got[1] != "b" || got[2] != "C" {
		t.Fatalf("got %q", got)
	}
}
