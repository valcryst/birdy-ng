package main

import (
	"os"
	"strings"
	"testing"
)

func TestVersionMatchesBirdy(t *testing.T) {
	source, err := os.ReadFile("../../../internal/buildinfo/buildinfo.go")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(source), `var Version = "`+version+`"`) {
		t.Errorf("labrunner-ng is %s, Birdy-ng has another version", version)
	}
}
