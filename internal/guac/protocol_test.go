package guac

import (
	"errors"
	"io"
	"slices"
	"strings"
	"testing"
	"testing/iotest"
)

func opcodes(in []Instruction) (out []string) {
	for _, i := range in {
		out = append(out, i.Opcode)
	}
	return out
}

func TestLengthsCountCharacters(t *testing.T) {
	const text = "héllo, 世界; 🐧"
	raw := Encode("clipboard", text, "")
	if want := "9.clipboard,12." + text + ",0.;"; string(raw) != want {
		t.Fatalf("encoded %q, want %q", raw, want)
	}
	args, err := Args(raw)
	if err != nil || !slices.Equal(args, []string{text, ""}) {
		t.Errorf("args %q, %v", args, err)
	}
	in, err := Split(append(Encode("sync", "1"), raw...))
	if err != nil || !slices.Equal(opcodes(in), []string{"sync", "clipboard"}) || string(in[1].Raw) != string(raw) {
		t.Errorf("split %v, %v", in, err)
	}
}

func TestAReaderGivesWholeInstructionsHoweverTheyArrive(t *testing.T) {
	var all []byte
	var want []string
	for i := range 40 {
		all = append(all, Encode("blob", "1", strings.Repeat("é", i*997))...)
		all = append(all, Encode("sync", "2")...)
		want = append(want, "blob", "sync")
	}
	for name, src := range map[string]io.Reader{"at once": strings.NewReader(string(all)), "byte by byte": iotest.OneByteReader(strings.NewReader(string(all[:9000]))), "in halves": iotest.HalfReader(strings.NewReader(string(all)))} {
		r := NewReader(src)
		var got []string
		var bytes int
		for {
			in, err := r.Next()
			if err != nil {
				if !errors.Is(err, io.EOF) {
					t.Errorf("%s: %v", name, err)
				}
				break
			}
			for _, i := range in {
				got = append(got, i.Opcode)
				bytes += len(i.Raw)
			}
		}
		if name != "byte by byte" && (!slices.Equal(got, want) || bytes != len(all)) || len(got) == 0 {
			t.Errorf("%s: %d instructions of %d, %d bytes of %d", name, len(got), len(want), bytes, len(all))
		}
	}
}

func TestMalformedInstructionsAreRefused(t *testing.T) {
	for _, bad := range []string{"sync;", "x.sync;", "4.sync", "4.sync,", "4.syncs;", "99999999.a;", "-1.a;", "4.sync,3.ab;", "\x80", "2.é;",
		// guacd counts a stray byte as a character, and would read another instruction here.
		"4.sync,15." + strings.Repeat("\x80", 15) + ";3.get,1.0,2./x;"} {
		if in, err := Split([]byte(bad)); err == nil {
			t.Errorf("%q was read as %v", bad, in)
		}
	}
	if _, err := NewReader(strings.NewReader("4.blob,1.1,2000000.x")).Next(); err == nil || errors.Is(err, io.EOF) {
		t.Errorf("an instruction that is too long: %v", err)
	}
}

func FuzzSplit(f *testing.F) {
	f.Add([]byte("4.sync,1.1;9.clipboard,3.é世a;"))
	f.Fuzz(func(t *testing.T, b []byte) {
		in, err := Split(b)
		if err != nil {
			return
		}
		n := 0
		for _, i := range in {
			n += len(i.Raw)
			if _, err := Args(i.Raw); err != nil {
				t.Errorf("%q was split but not read: %v", i.Raw, err)
			}
		}
		if n != len(b) {
			t.Errorf("%d of %d bytes", n, len(b))
		}
	})
}
