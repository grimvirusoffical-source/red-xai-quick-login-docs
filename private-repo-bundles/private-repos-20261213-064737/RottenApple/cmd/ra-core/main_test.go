package main

import (
	"path/filepath"
	"rottenapple/racore"
	"strings"
	"testing"
)

func testCommon(t *testing.T) *common {
	t.Helper()
	dir := t.TempDir()
	secrets := filepath.Join(dir, "secrets.json")
	if err := keygen([]string{"--out", secrets}); err != nil {
		t.Fatal(err)
	}
	return &common{secrets: secrets, memory: true, staging: filepath.Join(dir, "staging"), chunkMB: 4, recoveryPolicy: racore.RecoveryCodesOnly, noScan: true}
}

func TestFakeMoneyAndFakeIDAreRefusedInProduction(t *testing.T) {
	for _, set := range []func(*common){func(c *common) { c.stubPayments = true }, func(c *common) { c.demoID = true }} {
		c := testCommon(t)
		c.production = true
		set(c)
		if _, err := build(c); err == nil || !strings.Contains(err.Error(), "--production refuses") {
			t.Fatalf("want a refusal, got %v", err)
		}
	}
}

func TestStubPaymentsAreOptIn(t *testing.T) {
	c := testCommon(t)
	svc, err := build(c)
	if err != nil {
		t.Fatal(err)
	}
	_ = svc
	c2 := testCommon(t)
	c2.stubPayments, c2.demoID = true, true
	if _, err := build(c2); err != nil {
		t.Fatal(err)
	}
}
