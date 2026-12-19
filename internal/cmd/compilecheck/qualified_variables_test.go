package main

import (
	"fmt"
	"strings"
	"testing"
)

func TestQualifiedModuleLongCommandUnknownReferences(t *testing.T) {
	status, out, errOut := invoke("-project", "Experiment", "-attributes-known-empty", "-module", "Consumer=testdata/qualified-long-consumer.bas", "-module", "Provider=testdata/qualified-long-provider.bas")
	if status != 3 || errOut != "" || strings.Contains(out, ": violation ") || !strings.Contains(out, "compile.name-lookup-unverified") || !strings.Contains(out, "reference names/metadata unknown") {
		t.Fatalf("QV05 normal command must keep unknown references: %d %s %s", status, out, errOut)
	}
	for _, nl := range []string{"\n", "\r\n"} {
		text := strings.ReplaceAll("' 日本語😀\nOption Explicit\nSub Entry()\nDim x As Long\nx = Provider.total\nProvider.total = 1\nEnd Sub\n", "\n", nl)
		path := writeSource(t, text)
		status, out, errOut := invoke("-project", "Experiment", "-attributes-known-empty", "-module", "Consumer="+path, "-module", "Provider=testdata/qualified-long-provider.bas")
		read, write := strings.Index(text, "Provider.total"), strings.LastIndex(text, "Provider.total")
		for _, want := range []string{
			fmt.Sprintf(":5:5 bytes[%d,%d): incomplete compile.name-lookup-unverified", read, read+len("Provider.total")),
			fmt.Sprintf(":6:1 bytes[%d,%d): incomplete compile.value-assignment-unverified", write, write+len("Provider.total")),
			"literal-assignments=0 value-assignments=0 calls=0", "whole-project validity not established",
		} {
			if status != 3 || errOut != "" || !strings.Contains(out, want) {
				t.Fatalf("QV02/05 want %s: %d %s %s", want, status, out, errOut)
			}
		}
	}
}
