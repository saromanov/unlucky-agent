package main

import (
	"os"
	"testing"
)

func TestBundledDemo(t *testing.T) {
	b, err := os.ReadFile("../../scenarios/S18.yaml")
	if err != nil || string(b) != demoCase {
		t.Fatalf("refresh bundled S18: %v", err)
	}
}
