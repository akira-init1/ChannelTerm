package ssh

import (
	"io/fs"
	"testing"
)

func TestSCPMetadataTypesAndBounds(t *testing.T) {
	for _, tc := range []struct {
		attr string
		kind fs.FileMode
	}{
		{"81a4 42", 0}, {"41ed 4096", fs.ModeDir}, {"a1ff 3", fs.ModeSymlink}, {"11a4 0", fs.ModeIrregular},
	} {
		info, err := parseSCPStat("entry", tc.attr)
		if err != nil || info.Mode.Type() != tc.kind {
			t.Errorf("%s: %+v %v", tc.attr, info, err)
		}
	}
	for _, bad := range []string{"", "10000 0", "8180 -1", "8180 9223372036854775808", "8180 3 extra"} {
		if _, err := parseSCPStat("entry", bad); err == nil {
			t.Errorf("accepted invalid attributes %q", bad)
		}
	}
	for _, bad := range []string{"relative", "/", "/one/../two", "/bad\nname", "/bad\x00name"} {
		if _, err := scpMetadataCommand(bad, "true"); err == nil {
			t.Errorf("accepted invalid path %q", bad)
		}
	}
	w := fileCheckOutput{limit: 8}
	for _, s := range []string{"12345", "6789", "abc"} {
		n, err := w.Write([]byte(s))
		if n != len(s) || err != nil {
			t.Fatalf("drain %d %v", n, err)
		}
	}
	if string(w.data) != "12345678" || !w.overflow {
		t.Fatal("oversized response was not bounded")
	}
}

func TestSCPListRejectsUnsafeNamesAndTruncatedRecords(t *testing.T) {
	for _, bad := range []string{"../child\x008180 0\n", "one/two\x008180 0\n", "name\nmore\x008180 0\n", "incomplete", "name\x008180 0", "name\x008180 -2\n"} {
		if _, err := parseSCPList(bad); err == nil {
			t.Error("accepted invalid directory record")
		}
	}
	entries, err := parseSCPList(".hidden\x008180 0\n-foo's file\x0041ed 4096\n")
	if err != nil || len(entries) != 2 || entries[0].Name != ".hidden" || !entries[1].Mode.IsDir() {
		t.Fatalf("directory metadata: %+v %v", entries, err)
	}
}
