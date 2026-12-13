package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDefaultOwnerAllowlistIsBothAddresses(t *testing.T) {
	c := testCommon(t)
	svc, err := build(c)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if _, err := svc.BootstrapOwner(ctx, "grimvirusoffical@gmail.com", "a long owner password 1"); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.AddOwner(ctx, "stranger@example.com", "a long owner password 3"); err == nil {
		t.Fatal("an address off the default allowlist became owner")
	}
	if _, err := svc.AddOwner(ctx, "support@infected-nation.com", "a long owner password 2"); err != nil {
		t.Fatalf("second owner: %v", err)
	}
}

func TestStoreKeygenAndProductionNeedsIt(t *testing.T) {
	dir := t.TempDir()
	key := filepath.Join(dir, "store.key")
	if err := storeKeygen([]string{"--out", key}); err != nil {
		t.Fatal(err)
	}
	if st, _ := os.Stat(key); st.Mode().Perm() != 0o600 {
		t.Fatalf("store key mode %v", st.Mode())
	}
	if err := storeKeygen([]string{"--out", key}); err == nil {
		t.Fatal("store-keygen overwrote an existing key")
	}
	c := testCommon(t)
	c.storeKey = key
	svc, err := build(c)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.StatusTicket(context.Background()); err != nil {
		t.Fatalf("status ticket with a store key: %v", err)
	}
	os.Chmod(key, 0o644)
	if _, err := build(c); err == nil {
		t.Fatal("a world-readable store key was accepted")
	}
	c2 := testCommon(t)
	c2.production = true
	if _, err := build(c2); err == nil || !strings.Contains(err.Error(), "--store-key") {
		t.Fatalf("production without a store key: %v", err)
	}
}
