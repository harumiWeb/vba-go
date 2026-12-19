package main

import (
	"fmt"
	"strings"
	"testing"
)

func TestStandardExportFileCommand(t *testing.T) {
	const path = "testdata/export-different-filename.bas"
	status, out, errOut := invoke("-project", "Experiment", "-standard-export", path)
	if status != 3 || errOut != "" || !strings.Contains(out, `module "Actual" file "`+path+`"`) || !strings.Contains(out, "literal-assignments=1") || !strings.Contains(out, "compile.context") || strings.Contains(out, "compile.unsupported") || strings.Contains(out, "compile.export-name-unverified") || !strings.Contains(out, "compile.references-unverified") {
		t.Fatalf("EX01/02 file: %d %s %s", status, out, errOut)
	}
	status, out, errOut = invoke("-project", "Experiment", "-standard-export", path, "-standard-export", path)
	if status != 1 || errOut != "" || !strings.Contains(out, ":1:22 bytes[21,27): violation compile.duplicate-module") || !strings.Contains(out, "related:") {
		t.Fatalf("EX09 file identity: %d %s %s", status, out, errOut)
	}
}

func TestStandardExportCommandOriginalPositions(t *testing.T) {
	for _, newline := range []string{"\n", "\r\n"} {
		text := strings.ReplaceAll("Attribute VB_Name = \"Actual\"\nOption Explicit\n'日本語😀\nSub Work()\nDim x As Long\n Dim X As Long\nEnd Sub\n", "\n", newline)
		path := writeSource(t, text)
		status, out, errOut := invoke("-project", "Experiment", "-standard-export", path)
		start := strings.Index(text, "X As")
		if status != 1 || errOut != "" || !strings.Contains(out, fmt.Sprintf(":6:6 bytes[%d,%d): violation compile.duplicate-local", start, start+1)) || !strings.Contains(out, ":5:5 bytes[") || !strings.Contains(out, "compile.context") {
			t.Fatalf("EX03: %d %s %s", status, out, errOut)
		}
	}
}

func TestStandardExportCommandPending(t *testing.T) {
	for _, text := range []string{
		"Option Explicit\nSub Work()\nEnd Sub\n",
		"Attribute VB_Name = \"Actual\"\nAttribute VB_Name = \"Other\"\nOption Explicit\n",
		"Attribute VB_Name = 1\nOption Explicit\n",
		"Attribute VB_Name = \"Actual\"\nSub (\n",
	} {
		status, out, errOut := invoke("-project", "Experiment", "-standard-export", writeSource(t, text))
		if status != 3 || errOut != "" || !strings.Contains(out, `module ""`) || !strings.Contains(out, "compile.export-name-unverified") || strings.Contains(out, ": violation ") {
			t.Fatalf("EX05/06/08: %d %s %s", status, out, errOut)
		}
	}
	status, out, errOut := invoke("-project", "Experiment", "-standard-export", writeSource(t, "Attribute VB_Name = \"Actual\"\nAttribute VendorFlag = True\nOption Explicit\n"))
	if status != 3 || errOut != "" || !strings.Contains(out, `module "Actual"`) || !strings.Contains(out, "compile.unsupported") || !strings.Contains(out, "compile.context") {
		t.Fatalf("EX04: %d %s %s", status, out, errOut)
	}
}

func TestStandardExportCommandInputErrors(t *testing.T) {
	const path = "testdata/export-different-filename.bas"
	for _, args := range [][]string{
		{"-standard-export", path},
		{"-project", "Experiment", "-standard-export", ""},
		{"-project", "Experiment", "-standard-export", "does-not-exist.bas"},
		{"-project", "Experiment", "-standard-export", path, "-module", "ExplicitName=" + path},
		{"-project", "Experiment", "-standard-export", path, "-attributes-known-empty"},
		{"-project", "Experiment", "-standard-export", writeSource(t, "\xff")},
	} {
		status, out, errOut := invoke(args...)
		if status != 2 || out != "" || !strings.Contains(errOut, "input-error:") {
			t.Fatalf("args=%q: %d %s %s", args, status, out, errOut)
		}
	}
}
