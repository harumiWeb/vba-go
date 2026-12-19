package main

import (
	"os"
	"strings"
	"testing"
)

func twoModuleSources(t *testing.T) (string, string) {
	t.Helper()
	read := func(name string) string {
		b, err := os.ReadFile("testdata/two-module-" + name + ".bas")
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	return read("caller"), read("provider")
}

// Expectations precede this adapter: item169 T01-T07, pinned MS-VBAL
// 4.1/4.2/5.6.10 and the existing Function/ByVal/ByRef contracts.
// These are synthetic caller assertions, never Microsoft observations.
func TestReferenceNamesTwoModuleCases(t *testing.T) {
	caller, provider := twoModuleSources(t)
	for _, tc := range []struct {
		id, callerName, providerName, caller, provider, violation string
	}{
		{"T01", "Caller", "Provider", caller, provider, ""},
		{"T02", "Caller", "Provider", strings.ReplaceAll(caller, "Calculate(x)", "Calculate(x, 2)"), provider, "compile.argument-count"},
		{"T03", "Caller", "Provider", strings.ReplaceAll(strings.ReplaceAll(strings.ReplaceAll(caller, "x As Long", "x As String"), "x = 1", `x = "1"`), "x = Provider.Calculate(x)", "Call Provider.Calculate(x)"), strings.ReplaceAll(provider, "ByVal", "ByRef"), "compile.argument-type"},
		{"T04", "Caller", "cALLER", caller, provider, "compile.duplicate-module"},
		{"T05", "dEMO", "Provider", caller, provider, "compile.module-project-name-conflict"},
		{"T06", "Caller", "Provider", strings.ReplaceAll(caller, "Dim x As Long", "Dim x As Long\n    Dim X As Long"), provider, "compile.duplicate-local"},
		{"T07", "Caller", "Provider", caller, strings.ReplaceAll(provider, "    Calculate = n", "    Const extra = 1\n    Calculate = n"), ""},
	} {
		for _, known := range []bool{false, true} {
			t.Run(tc.id+map[bool]string{false: "/unknown", true: "/asserted"}[known], func(t *testing.T) {
				args := []string{"-project", "Demo", "-attributes-known-empty", "-module", tc.callerName + "=" + writeSource(t, tc.caller), "-module", tc.providerName + "=" + writeSource(t, tc.provider)}
				if known {
					args = append(args, "-reference-names-complete", "-reference-name", "VBA")
				}
				status, out, errOut := invoke(args...)
				violation := tc.violation
				if !known && (tc.id == "T02" || tc.id == "T03") {
					violation = "" // A signature cannot be selected with unknown reference names.
				}
				wantStatus := 3
				if violation != "" {
					wantStatus = 1
				}
				if status != wantStatus || errOut != "" || !strings.Contains(out, "compile.references-unverified") || !strings.Contains(out, "compile.project-checks-unverified") || !strings.Contains(out, "whole-project validity not established; no execution performed") {
					t.Fatalf("%d %s %s", status, out, errOut)
				}
				if violation != "" && !strings.Contains(out, "violation "+violation) || violation == "" && strings.Contains(out, ": violation ") {
					t.Fatalf("expected violation %q: %s", violation, out)
				}
				wantCall := known && tc.id != "T04" && tc.id != "T05"
				if strings.Contains(out, "calls=1") != wantCall || !known && !strings.Contains(out, "compile.call-lookup-unverified") {
					t.Fatalf("call selection %t: %s", wantCall, out)
				}
				if known && (tc.id == "T01" || tc.id == "T07") && !strings.Contains(out, "value-assignments=1 calls=1") {
					t.Fatalf("checked ByVal result assignment missing: %s", out)
				}
				if tc.id == "T03" && (strings.Contains(out, "compile.byref-parameter-unverified") || known && !strings.Contains(out, "compile.call-arguments-unverified")) || tc.id == "T07" && (!strings.Contains(out, "compile.unsupported") || !strings.Contains(out, "compile.function-result-unverified")) {
					t.Fatalf("independent incompleteness missing: %s", out)
				}
			})
		}
	}
}

func TestReferenceNameStatesAndOrder(t *testing.T) {
	caller, provider := twoModuleSources(t)
	a, b := "Caller="+writeSource(t, caller), "Provider="+writeSource(t, provider)
	for _, tc := range []struct {
		id        string
		flags     []string
		known     bool
		violation string
	}{
		{"unknown", nil, false, ""},
		{"false", []string{"-reference-names-complete=false"}, false, ""},
		{"empty", []string{"-reference-names-complete"}, true, ""},
		{"VBA", []string{"-reference-names-complete", "-reference-name", "VBA"}, true, ""},
		{"conflict", []string{"-reference-name", "VBA", "-reference-name", "pROVIDER", "-reference-names-complete"}, true, "compile.module-reference-name-conflict"},
		{"duplicate", []string{"-reference-names-complete", "-reference-name", "VBA", "-reference-name", "vba"}, true, "compile.duplicate-reference-name"},
		{"unverified-name", []string{"-reference-names-complete", "-reference-name", "参照"}, true, ""},
	} {
		for _, reverse := range []bool{false, true} {
			t.Run(tc.id+map[bool]string{false: "/forward", true: "/reverse"}[reverse], func(t *testing.T) {
				first, second := a, b
				if reverse {
					first, second = b, a
				}
				args := append([]string{"-project", "Demo", "-attributes-known-empty", "-module", first, "-module", second}, tc.flags...)
				status, out, errOut := invoke(args...)
				wantStatus := 3
				if tc.violation != "" {
					wantStatus = 1
				}
				if status != wantStatus || errOut != "" || strings.Contains(out, "caller-asserted complete") != tc.known || !strings.Contains(out, "compile.references-unverified") {
					t.Fatalf("%d %s %s", status, out, errOut)
				}
				wantCall := tc.known && tc.violation == "" && tc.id != "unverified-name"
				if strings.Contains(out, "calls=1") != wantCall || tc.violation != "" && !strings.Contains(out, "violation "+tc.violation) || tc.violation == "" && strings.Contains(out, ": violation ") {
					t.Fatalf("reference fact/violation: %s", out)
				}
				if tc.id == "empty" && !strings.Contains(out, "including implicit references)=[]") {
					t.Fatalf("explicit empty not displayed: %s", out)
				}
				if strings.Index(out, "module \"Caller\" file") > strings.Index(out, "module \"Provider\" file") != reverse {
					t.Fatalf("input order lost: %s", out)
				}
			})
		}
	}
}

func TestReferenceNameInputErrorsAndHelp(t *testing.T) {
	base := []string{"-project", "Demo", "-module", "Caller=testdata/two-module-caller.bas"}
	for _, flags := range [][]string{
		{"-reference-name", "VBA"},
		{"-reference-names-complete=false", "-reference-name", "VBA"},
		{"-reference-names-complete="},
		{"-reference-names-complete=maybe"},
		{"-reference-names-complete", "-reference-names-complete=false"},
		{"-reference-names-complete", "-reference-names-complete"},
		{"-reference-names-complete", "-reference-name="},
		{"-reference-names-complete", "-reference-name", " \t"},
		{"-reference-names-complete", "-reference-name"},
		{"-reference-names-complete", "unexpected"},
		{"-reference-names-complete", "-references", "VBA"},
	} {
		status, out, errOut := invoke(append(append([]string{}, base...), flags...)...)
		if status != 2 || out != "" || !strings.Contains(errOut, "input-error:") {
			t.Fatalf("%q: %d %s %s", flags, status, out, errOut)
		}
	}
	for _, flags := range [][]string{{"-reference-names-complete"}, {"-reference-names-complete=false"}, {"-reference-name", "VBA"}} {
		// Reject before acquisition, even when the export does not exist.
		args := append([]string{"-project", "Demo", "-standard-export", "missing.bas"}, flags...)
		status, out, errOut := invoke(args...)
		if status != 2 || out != "" || !strings.Contains(errOut, "standard-export are unsupported") {
			t.Fatalf("%q: %d %s %s", flags, status, out, errOut)
		}
	}
	status, out, errOut := invoke("-help")
	for _, want := range []string{"reference-names-complete", "reference-name", "implicit references", "explicit empty", "default: unknown", "no metadata/environment acquisition"} {
		if status != 0 || out != "" || !strings.Contains(errOut, want) {
			t.Fatalf("missing help %q: %d %s %s", want, status, out, errOut)
		}
	}
}
