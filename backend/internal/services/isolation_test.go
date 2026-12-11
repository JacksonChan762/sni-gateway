package services

import (
	"crypto/sha256"
	"fmt"
	"sni-gateway/internal/models"
	"strings"
	"testing"
)

func TestSubscriptionGuard(t *testing.T) {
	body := []byte("a.example")
	token := fmt.Sprintf("%x", sha256.Sum256(body))
	if checkReplacement(10, 0, nil, token) == nil || checkReplacement(10, 1, body, "") == nil || checkReplacement(10, 1, []byte("different"), token) == nil || checkReplacement(10, 1, body, token) != nil {
		t.Fatal("unsafe replacement guard")
	}
	_, err := fetchSubscription(NewSubscriptionManager(nil).client, ":invalid?secret=SENSITIVE")
	if err == nil || strings.Contains(err.Error(), "SENSITIVE") {
		t.Fatal("download error contained private URL")
	}
}

func TestMergeOwnSubscriptionOnly(t *testing.T) {
	a, b := uint(1), uint(2)
	live := routeSnapshot{Rules: []models.Rule{{ID: 1, Source: "manual"}, {ID: 2, Source: "subscription", SubID: &a}, {ID: 3, Source: "subscription", SubID: &b}}}
	update := routeSnapshot{Rules: []models.Rule{{ID: 4, Source: "subscription", SubID: &a, ExitID: &b}}, Exits: []models.Exit{{ID: 1, Name: "unrelated"}, {ID: 2, Name: "needed"}}}
	result, err := mergeSubscription(live, update, a)
	if err != nil || len(result.Rules) != 3 || result.Rules[0].ID != 1 || result.Rules[1].ID != 3 || result.Rules[2].ID != 4 || len(result.Exits) != 1 || result.Exits[0].Name != "needed" {
		t.Fatalf("merge %+v %v", result, err)
	}
	removed, err := mergeSubscription(result, routeSnapshot{}, a)
	if err != nil || len(removed.Rules) != 2 || removed.Rules[1].ID != 3 {
		t.Fatal("unexpected delete")
	}
	if _, err := mergeSubscription(live, update, b); err == nil {
		t.Fatal("accepted unrelated source")
	}
}

func TestRouteRevisionIgnoresPresentationFields(t *testing.T) {
	id := uint(2)
	snapshot := routeSnapshot{
		Rules: []models.Rule{{ID: 1, Type: "exact", Pattern: "a.example", ExitID: &id, Priority: 10, Enabled: true}},
		Exits: []models.Exit{{ID: id, Name: "west", Enabled: true}},
	}
	before := routeDigest(snapshot)
	snapshot.Rules[0].FolderID = &id
	snapshot.Exits[0].Status = "running"
	if before != routeDigest(snapshot) {
		t.Fatal("presentation-only change invalidated revision")
	}
	snapshot.Rules[0].Priority++
	if before == routeDigest(snapshot) {
		t.Fatal("routing change missed")
	}
}
