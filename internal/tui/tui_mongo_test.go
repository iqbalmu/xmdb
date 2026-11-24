package tui

import (
	"testing"
)

func TestParseMongoQuickExpr(t *testing.T) {
	act, err := parseMongoQuickExpr(`db.getCollection("users").find({"active": true}).skip(10).limit(20).toArray()`)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if act.kind != "find" || act.collection != "users" || act.argJSON != `{"active": true}` || act.skip != 10 || act.limit != 20 {
		t.Fatalf("unexpected parsed action: %+v", act)
	}

	act, err = parseMongoQuickExpr(`db.orders.countDocuments({"total": {"$gt": 100}})`)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if act.kind != "count" || act.collection != "orders" {
		t.Fatalf("unexpected parsed count action: %+v", act)
	}

	act, err = parseMongoQuickExpr(`{"ping": 1}`)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if act.kind != "runCommand" {
		t.Fatalf("expected runCommand, got %+v", act)
	}
}
