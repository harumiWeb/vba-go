package nameevidence

import (
	"encoding/binary"
	"fmt"
	"strconv"
	"strings"

	"github.com/harumiWeb/vba-go/internal/parser"
	"github.com/harumiWeb/vba-go/internal/source"
)

const (
	maxSavedBytes      = 1 << 20
	maxSavedReferences = 256
)

// These ranges use decompressed dir/source bytes, never CFB sector positions.
type byteRange struct{ start, end int }

type savedBytes struct {
	dir, module []byte
	references  byteRange // [PROJECTINFORMATION end, PROJECTMODULES start).
	codepage    uint16    // Explicit caller claim; only 1252 ASCII is supported.
}

type savedReference struct {
	storedIndex                int       // Storage order only; never reference precedence.
	location                   byteRange // Absolute in the owned decompressed dir.
	raw                        rawArtifact
	name                       *string // nil is omitted REFNAME, distinct from an empty name.
	libid, guid, path, display string
	major, minor               uint16
	lcid                       uint32
	declaredSize               uint32 // MUST be ignored on read, retained for provenance.
}

type attributeState uint8

const (
	attributeUnknown attributeState = iota
	attributeMissing
	attributeFalse
	attributeTrue
	attributeDuplicate
)

// No conversion to compile.Project or name-search evidence exists. A successful
// read establishes neither the caller's association nor a complete project.
type savedInput struct {
	request         request
	dir, module     rawArtifact
	referenceBlock  byteRange
	codepage        uint16
	references      []savedReference
	snapshot        source.Snapshot
	attributes      []parser.HeaderAttribute
	headerScanned   bool
	globalNamespace attributeState
}

func (s *savedInput) matchesRequest(r request) bool { return s.request == r }
func (*savedInput) unknowns() unknowns              { return unknowns{} }

// loadSaved accepts explicit, already decompressed bytes only. No file, registry,
// reference-path lookup, transcoding, CFB parsing or decompression occurs here.
// Failures return no partial input; record failures include a dir offset, never
// source/LIBID contents. Boundary/encoding failures precede record reading.
func loadSaved(r request, in savedBytes) (*savedInput, error) {
	if r.project == nil || !r.caller.IsValid() || !plainLatin(r.name) || r.conditions == "" {
		return nil, fmt.Errorf("nameevidence: incomplete saved request")
	}
	if len(in.dir) > maxSavedBytes || len(in.module) > maxSavedBytes {
		return nil, fmt.Errorf("nameevidence: saved byte limit")
	}
	start, end := in.references.start, in.references.end
	if start < 0 || end < start || len(in.dir) < 2 || end > len(in.dir)-2 {
		return nil, fmt.Errorf("nameevidence: saved reference boundary")
	}
	if binary.LittleEndian.Uint16(in.dir[end:end+2]) != 0x000F {
		return nil, fmt.Errorf("nameevidence: missing PROJECTMODULES marker at %d", end)
	}
	if in.codepage != 1252 {
		return nil, fmt.Errorf("nameevidence: unsupported saved codepage")
	}
	if !ascii(in.module, false) || string(in.module) != r.caller.Text() {
		return nil, fmt.Errorf("nameevidence: unsupported module encoding or caller snapshot mismatch")
	}
	s := &savedInput{request: r, dir: own(in.dir), module: own(in.module), referenceBlock: in.references, codepage: in.codepage, snapshot: r.caller}
	c := savedCursor{raw: s.dir.bytes, pos: start, end: end}
	for c.pos < end {
		if len(s.references) == maxSavedReferences {
			return nil, c.failure("reference limit")
		}
		ref, err := c.reference()
		if err != nil {
			return nil, err
		}
		ref.storedIndex = len(s.references)
		s.references = append(s.references, ref)
	}
	doc, err := parser.ParseStandardModuleSnapshot(r.caller)
	if err != nil {
		return nil, err
	}
	defer doc.Close()
	s.attributes, s.headerScanned, err = doc.HeaderAttributes()
	if err != nil {
		return nil, err
	}
	s.globalNamespace = classifyGlobalNamespace(s.attributes, s.headerScanned)
	return s, nil
}

func classifyGlobalNamespace(attrs []parser.HeaderAttribute, complete bool) attributeState {
	state, count := attributeMissing, 0
	for _, a := range attrs {
		if !strings.EqualFold(a.Name.Text, "VB_GlobalNameSpace") {
			continue
		}
		count++
		switch {
		case strings.EqualFold(a.Value.Text, "True"):
			state = attributeTrue
		case strings.EqualFold(a.Value.Text, "False"):
			state = attributeFalse
		default:
			state = attributeUnknown
		}
	}
	if count > 1 {
		return attributeDuplicate
	}
	if !complete {
		return attributeUnknown
	}
	return state
}

func ascii(raw []byte, allowNUL bool) bool {
	for _, b := range raw {
		if b >= 128 || b == 0 && !allowNUL {
			return false
		}
	}
	return true
}

type savedCursor struct {
	raw      []byte
	pos, end int
}

func (c *savedCursor) failure(reason string) error {
	return fmt.Errorf("nameevidence: saved dir at %d: %s", c.pos, reason)
}
func (c *savedCursor) take(n uint32) ([]byte, error) {
	// Compare in uint64 before converting/adding, including on 32-bit hosts.
	if uint64(n) > uint64(c.end-c.pos) {
		return nil, c.failure("truncated field")
	}
	start := c.pos
	c.pos += int(n)
	return c.raw[start:c.pos], nil
}
func (c *savedCursor) u16() (uint16, error) {
	b, err := c.take(2)
	if err != nil {
		return 0, err
	}
	return binary.LittleEndian.Uint16(b), nil
}
func (c *savedCursor) u32() (uint32, error) {
	b, err := c.take(4)
	if err != nil {
		return 0, err
	}
	return binary.LittleEndian.Uint32(b), nil
}
func (c *savedCursor) field() ([]byte, error) {
	n, err := c.u32()
	if err != nil {
		return nil, err
	}
	return c.take(n)
}
func (c *savedCursor) reference() (savedReference, error) {
	r := savedReference{location: byteRange{start: c.pos}}
	id, err := c.u16()
	if err != nil {
		return r, err
	}
	if id == 0x0016 {
		name, err := c.field()
		if err != nil {
			return r, err
		}
		if !ascii(name, false) || !plainLatin(string(name)) {
			return r, c.failure("unsupported reference name")
		}
		if _, err = c.u16(); err != nil {
			return r, err
		} // Reserved: ignored on read.
		wide, err := c.field()
		if err != nil {
			return r, err
		}
		if len(wide) != 2*len(name) {
			return r, c.failure("reference Unicode name mismatch")
		}
		for i, b := range name {
			if wide[2*i] != b || wide[2*i+1] != 0 {
				return r, c.failure("reference Unicode name mismatch")
			}
		}
		r.name = new(string(name))
		id, err = c.u16()
		if err != nil {
			return r, err
		}
	}
	if id != 0x000D {
		return r, c.failure("unsupported reference kind")
	}
	r.declaredSize, err = c.u32()
	if err != nil {
		return r, err
	}
	libid, err := c.field()
	if err != nil {
		return r, err
	}
	if !ascii(libid, false) {
		return r, c.failure("unsupported LIBID encoding")
	}
	r.libid = string(libid)
	if !r.parseLIBID() {
		return r, c.failure("unsupported LIBID shape")
	}
	if _, err = c.take(6); err != nil {
		return r, err
	} // Reserved1/2 ignored on read.
	r.location.end = c.pos
	r.raw = own(c.raw[r.location.start:r.location.end])
	return r, nil
}

// MS-OVBA 15.0 2.1.1.8: bounded hexadecimal components, G/H, GUID and
// optional path/display. These are saved claims, never a resolved library.
func (r *savedReference) parseLIBID() bool {
	p := strings.SplitN(r.libid, "#", 5)
	if len(p) != 5 || len(p[0]) != 41 || (p[0][:3] != `*\G` && p[0][:3] != `*\H`) {
		return false
	}
	g := p[0][3:]
	if g[0] != '{' || g[37] != '}' {
		return false
	}
	for i := 1; i < 37; i++ {
		if i == 9 || i == 14 || i == 19 || i == 24 {
			if g[i] != '-' {
				return false
			}
			continue
		}
		if !hexDigit(g[i]) {
			return false
		}
	}
	v := strings.Split(p[1], ".")
	if len(v) != 2 {
		return false
	}
	major, ok := boundedHex(v[0], 4)
	if !ok {
		return false
	}
	minor, ok := boundedHex(v[1], 4)
	if !ok {
		return false
	}
	lcid, ok := boundedHex(p[2], 8)
	if !ok {
		return false
	}
	if len(p[4]) > 255 {
		return false
	}
	r.guid, r.path, r.display = g, p[3], p[4]
	r.major, r.minor, r.lcid = uint16(major), uint16(minor), uint32(lcid)
	return true
}
func hexDigit(b byte) bool {
	return b >= '0' && b <= '9' || b >= 'a' && b <= 'f' || b >= 'A' && b <= 'F'
}
func boundedHex(s string, digits int) (uint64, bool) {
	if len(s) == 0 || len(s) > digits {
		return 0, false
	}
	for i := range len(s) {
		if !hexDigit(s[i]) {
			return 0, false
		}
	}
	n, err := strconv.ParseUint(s, 16, 32)
	return n, err == nil
}
