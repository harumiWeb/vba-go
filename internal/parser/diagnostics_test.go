package parser

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/harumiWeb/vba-go/internal/diagnostic"
	"github.com/harumiWeb/vba-go/internal/source"
)

func TestRecoveryDiagnostics(t *testing.T) {
	for _, tc := range []struct {
		name, text string
		code       diagnostic.Code
		start, end int
	}{
		// Expectations are literal offsets in reviewed adapter inputs. They
		// describe the pinned grammar, not Microsoft VBA compile outcomes.
		{"ERROR", "Sub Broken()\n    Dim value As Long\n", RecoveryError, 0, 35},
		{"missing-identifier", "Sub Broken()\n    value =\nEnd Sub\n", RecoveryMissing, 24, 24},
		{"anonymous-missing-close", "Sub Broken(ByVal value As Long\nEnd Sub\n", RecoveryMissing, 30, 30},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doc := parse(t, tc.text)
			snapshot, err := doc.Snapshot()
			if err != nil {
				t.Fatal(err)
			}
			got, err := doc.Diagnostics()
			if err != nil {
				t.Fatal(err)
			}
			again, err := doc.Diagnostics()
			if err != nil || !reflect.DeepEqual(got, again) {
				t.Fatalf("non-deterministic diagnostics: %v, %v, %v", got, again, err)
			}
			doc.Close()
			if len(got) != 1 {
				t.Fatalf("diagnostics = %+v, want one recovery observation", got)
			}
			d := got[0]
			start, end := d.Span.Bounds()
			if d.Code != tc.code || d.Kind != diagnostic.Incomplete || d.Reason != diagnostic.Unverified || d.Message == "" || !d.Span.HasLocation() || d.Span.Source() != snapshot || start != tc.start || end != tc.end {
				t.Fatalf("diagnostic after Close = %+v [%d,%d), want %s [%d,%d)", d, start, end, tc.code, tc.start, tc.end)
			}
			if d.Span.Source().Text() != tc.text {
				t.Fatal("source text lost after Close")
			}
			if got, err := doc.Diagnostics(); !errors.Is(err, ErrClosed) || got != nil {
				t.Fatalf("Diagnostics after Close = %v, %v", got, err)
			}
			if got, err := doc.Snapshot(); !errors.Is(err, ErrClosed) || got.IsValid() {
				t.Fatalf("Snapshot after Close = %v, %v", got, err)
			}
		})
	}
}

func TestMultipleRecoveryObservations(t *testing.T) {
	text := "Sub Main()\n    a =\n    b =\nEnd Sub\n"
	doc := parse(t, text)
	got, err := doc.Diagnostics()
	if err != nil || len(got) != 2 {
		t.Fatalf("diagnostics = %+v, %v; want both missing expressions", got, err)
	}
	doc.Close()
	for i, prefix := range []string{"a =", "b ="} {
		start, end := got[i].Span.Bounds()
		want := strings.Index(text, prefix) + len(prefix)
		if start != want || end != want || got[i].Code != RecoveryMissing || got[i].Kind != diagnostic.Incomplete || got[i].Reason != diagnostic.Unverified {
			t.Fatalf("observation %d = %+v [%d,%d), want [%d,%d)", i, got[i], start, end, want, want)
		}
	}
}

func TestDiagnosticsNonASCIIAndMultipleSources(t *testing.T) {
	for _, newline := range []string{"\n", "\r\n"} {
		text := "Sub Main()" + newline + "    value = \"結果😀\": other =" + newline + "End Sub" + newline
		first := parse(t, text)
		second := parse(t, text)
		var snapshots []source.Snapshot
		for _, doc := range []*Document{first, second} {
			got, err := doc.Diagnostics()
			if err != nil || len(got) != 1 {
				t.Fatalf("diagnostics = %+v, %v", got, err)
			}
			doc.Close()
			start, end := got[0].Span.Bounds()
			want := strings.Index(text, "other =") + len("other =")
			if start != want || end != want || got[0].Code != RecoveryMissing || got[0].Kind != diagnostic.Incomplete || got[0].Reason != diagnostic.Unverified || got[0].Span.Source().Text() != text {
				t.Fatalf("non-ASCII/newline range [%d,%d), want [%d,%d): %+v", start, end, want, want, got[0])
			}
			snapshots = append(snapshots, got[0].Span.Source())
		}
		if snapshots[0] == snapshots[1] {
			t.Fatal("separate documents with identical bytes share source identity")
		}
	}
}

func TestDiagnosticsCleanAndEOF(t *testing.T) {
	for _, text := range []string{"", fixture(t)} {
		doc := parse(t, text)
		got, err := doc.Diagnostics()
		if err != nil || len(got) != 0 {
			t.Fatalf("clean CST diagnostics = %v, %v", got, err)
		}
		snapshot, err := doc.Snapshot()
		if err != nil {
			t.Fatal(err)
		}
		doc.Close()
		span, err := snapshot.Span(len(text), len(text))
		if err != nil || !span.HasLocation() {
			t.Fatalf("EOF span after Close = %v, %v", span, err)
		}
	}
}
