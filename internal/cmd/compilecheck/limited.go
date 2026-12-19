package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"unicode/utf8"

	"github.com/harumiWeb/vba-go/internal/compile"
	"github.com/harumiWeb/vba-go/internal/source"
)

type assumptionsDocument struct {
	Version             *int                  `json:"version"`
	Supplier            *string               `json:"supplier"`
	Basis               *string               `json:"basis"`
	Target              *assumptionTarget     `json:"target"`
	SourceProject       *bool                 `json:"source_project"`
	SourceSetComplete   *bool                 `json:"source_set_complete"`
	ReferenceNamesBasis *string               `json:"reference_names_basis"`
	StandardLibrary     *assumptionLibrary    `json:"standard_library"`
	DirectHost          *assumptionDirectHost `json:"direct_host"`
}

type assumptionTarget struct {
	Project *string             `json:"project"`
	Modules *[]assumptionModule `json:"modules"`
}

type assumptionModule struct {
	Name             *string `json:"name"`
	ByteLength       *int    `json:"byte_length"`
	SHA256           *string `json:"sha256"`
	Kind             *string `json:"kind"`
	LogicalNameBasis *string `json:"logical_name_basis"`
	AttributeBasis   *string `json:"attribute_basis"`
}

type assumptionLibrary struct {
	Present   *bool   `json:"present"`
	Reference *string `json:"reference_name"`
	Basis     *string `json:"basis"`
}

type assumptionDirectHost struct {
	Noninterfering *bool             `json:"noninterfering"`
	Scope          *string           `json:"scope"`
	Mechanisms     map[string]string `json:"mechanisms"`
	Basis          *string           `json:"basis"`
}

func decodeAssumptions(data []byte) (compile.LimitedAssumptions, string, error) {
	if !utf8.Valid(data) {
		return compile.LimitedAssumptions{}, "", errors.New("assumption file must be UTF-8")
	}
	if err := rejectDuplicateJSONKeys(data); err != nil {
		return compile.LimitedAssumptions{}, "", err
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	var doc assumptionsDocument
	if err := dec.Decode(&doc); err != nil {
		return compile.LimitedAssumptions{}, "", fmt.Errorf("invalid assumptions JSON: %w", err)
	}
	if err := ensureJSONEOF(dec); err != nil {
		return compile.LimitedAssumptions{}, "", err
	}
	if doc.Version == nil {
		return compile.LimitedAssumptions{}, "", errors.New("assumptions version is required")
	}
	if *doc.Version != 1 {
		return compile.LimitedAssumptions{}, "", fmt.Errorf("unsupported assumptions version %d", *doc.Version)
	}
	a := compile.LimitedAssumptions{Version: *doc.Version}
	missing := []string{}
	stringValue := func(v *string, name string) string {
		if v == nil || strings.TrimSpace(*v) == "" {
			missing = append(missing, name)
			return ""
		}
		return *v
	}
	boolValue := func(v *bool, name string) bool {
		if v == nil || !*v {
			missing = append(missing, name)
			return false
		}
		return true
	}
	a.Supplier = stringValue(doc.Supplier, "supplier")
	a.Basis = stringValue(doc.Basis, "basis")
	if doc.Target == nil {
		missing = append(missing, "target")
	} else {
		a.TargetProject = stringValue(doc.Target.Project, "target.project")
		if doc.Target.Modules == nil {
			missing = append(missing, "target.modules")
		} else {
			for i, m := range *doc.Target.Modules {
				name := stringValue(m.Name, fmt.Sprintf("target.modules[%d].name", i))
				kind := stringValue(m.Kind, fmt.Sprintf("target.modules[%d].kind", i))
				logical := stringValue(m.LogicalNameBasis, fmt.Sprintf("target.modules[%d].logical_name_basis", i))
				attribute := stringValue(m.AttributeBasis, fmt.Sprintf("target.modules[%d].attribute_basis", i))
				hash := stringValue(m.SHA256, fmt.Sprintf("target.modules[%d].sha256", i))
				if hash != "" {
					decoded, decodeErr := hex.DecodeString(hash)
					if decodeErr != nil || len(decoded) != sha256.Size {
						return compile.LimitedAssumptions{}, "", fmt.Errorf("target.modules[%d].sha256 must be 64 hexadecimal characters", i)
					}
				}
				length := -1
				if m.ByteLength != nil && *m.ByteLength < 0 {
					return compile.LimitedAssumptions{}, "", fmt.Errorf("target.modules[%d].byte_length must be nonnegative", i)
				}
				if m.ByteLength == nil {
					missing = append(missing, fmt.Sprintf("target.modules[%d].byte_length", i))
				} else {
					length = *m.ByteLength
				}
				a.TargetModules = append(a.TargetModules, compile.LimitedModuleAssumption{Name: name, ByteLength: length, SHA256: hash, Kind: kind, LogicalNameBasis: logical, AttributeBasis: attribute})
			}
		}
	}
	a.SourceProject = boolValue(doc.SourceProject, "source_project")
	a.SourceSetComplete = boolValue(doc.SourceSetComplete, "source_set_complete")
	a.ReferenceNamesBasis = stringValue(doc.ReferenceNamesBasis, "reference_names_basis")
	if doc.StandardLibrary == nil {
		missing = append(missing, "standard_library")
	} else {
		a.LibraryPresent = boolValue(doc.StandardLibrary.Present, "standard_library.present")
		a.LibraryName = stringValue(doc.StandardLibrary.Reference, "standard_library.reference_name")
		a.LibraryBasis = stringValue(doc.StandardLibrary.Basis, "standard_library.basis")
	}
	if doc.DirectHost == nil {
		missing = append(missing, "direct_host")
	} else {
		a.HostNoninterfering = boolValue(doc.DirectHost.Noninterfering, "direct_host.noninterfering")
		a.HostScope = stringValue(doc.DirectHost.Scope, "direct_host.scope")
		a.HostBasis = stringValue(doc.DirectHost.Basis, "direct_host.basis")
		a.HostMechanisms = doc.DirectHost.Mechanisms
		if a.HostMechanisms == nil {
			missing = append(missing, "direct_host.mechanisms")
		}
	}
	if len(missing) != 0 {
		return a, strings.Join(missing, ", "), nil
	}
	return a, "", nil
}

func writeLimitedResult(out io.Writer, result compile.LimitedCheckResult, a compile.LimitedAssumptions, references referenceOptions, missing string, locations map[source.Snapshot]string) {
	position := func(span source.Span) string { return formatPosition(span, locations) }
	fmt.Fprintf(out, "limited-check two-module-long-v1: %s\n", result.Result)
	fmt.Fprintf(out, "specification: %s\n", compile.BodySpecification)
	fmt.Fprintf(out, "supplier: %q; supplier basis: %q\n", a.Supplier, a.Basis)
	fmt.Fprintf(out, "environment conditions are supplier declarations; no host inspection; no Excel acquisition; ordinary project valid not established; no VBA execution\n")
	fmt.Fprintf(out, "reference names: complete=%t names=%q; library declaration: present=%t name=%q\n", references.complete, references.names, a.LibraryPresent, a.LibraryName)
	if result.AssumptionsPath != "" {
		fmt.Fprintf(out, "assumptions file: %q sha256=%s\n", result.AssumptionsPath, result.AssumptionsSHA256)
		fmt.Fprintln(out, "assumptions-json-original-begin")
		_, _ = out.Write(result.AssumptionsOriginal)
		if len(result.AssumptionsOriginal) == 0 || result.AssumptionsOriginal[len(result.AssumptionsOriginal)-1] != '\n' {
			fmt.Fprintln(out)
		}
		fmt.Fprintln(out, "assumptions-json-original-end")
	}
	for i, module := range result.Project.Modules {
		sum := sha256.Sum256([]byte(module.Source.Text()))
		fmt.Fprintf(out, "target[%d]: module=%q source=%q byte_length=%d sha256=%s identity=invocation-module-%d\n", i, module.Name, locations[module.Source], len(module.Source.Text()), hex.EncodeToString(sum[:]), i)
	}
	if missing != "" {
		fmt.Fprintf(out, "assumption input: incomplete: %s\n", missing)
	}
	for _, group := range result.Groups {
		fmt.Fprintf(out, "obligations %s: %s=%d\n", group.Name, group.State, group.Count)
	}
	if len(result.Reasons) == 0 {
		fmt.Fprintln(out, "limited reasons: none")
	}
	for _, reason := range result.Reasons {
		fmt.Fprintf(out, "%s: %s: %s\n", position(reason.Span), reason.Code, reason.Basis)
	}
	for _, obligation := range result.Obligations {
		fmt.Fprintf(out, "obligation %s/%s state=%s spec=%s at=%s: %s\n", obligation.Group, obligation.ID, obligation.State, obligation.Section, position(obligation.Span), obligation.Basis)
		for i, binding := range obligation.Bindings {
			role := "unknown"
			if i < len(obligation.BindingRoles) {
				role = obligation.BindingRoles[i]
			}
			fmt.Fprintf(out, "  binding role=%s at=%s\n", role, position(binding))
		}
	}
}

func ensureJSONEOF(dec *json.Decoder) error {
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return errors.New("assumptions file must contain exactly one JSON value")
	}
	return nil
}

func rejectDuplicateJSONKeys(data []byte) error {
	d := json.NewDecoder(bytes.NewReader(data))
	var value func() error
	value = func() error {
		tok, err := d.Token()
		if err != nil {
			return err
		}
		delim, ok := tok.(json.Delim)
		if !ok {
			return nil
		}
		switch delim {
		case '{':
			seen := map[string]bool{}
			for d.More() {
				keyToken, err := d.Token()
				if err != nil {
					return err
				}
				key, ok := keyToken.(string)
				if !ok {
					return errors.New("assumptions object key must be a string")
				}
				if seen[key] {
					return fmt.Errorf("duplicate assumptions JSON key %q", key)
				}
				seen[key] = true
				if err := value(); err != nil {
					return err
				}
			}
			_, err = d.Token()
			return err
		case '[':
			for d.More() {
				if err := value(); err != nil {
					return err
				}
			}
			_, err = d.Token()
			return err
		default:
			return errors.New("unexpected JSON delimiter")
		}
	}
	if err := value(); err != nil {
		return fmt.Errorf("invalid assumptions JSON: %w", err)
	}
	if _, err := d.Token(); err != io.EOF {
		return errors.New("assumptions file must contain exactly one JSON value")
	}
	return nil
}
