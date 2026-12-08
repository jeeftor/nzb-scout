package nzb

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

const normalFixture = `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE nzb PUBLIC "-//newzBin//DTD NZB 1.1//EN" "http://www.newzbin.com/DTD/nzb/nzb-1.1.dtd">
<nzb xmlns="http://www.newzbin.com/DTD/2003/nzb">
  <head>
    <meta type="title">Original title</meta>
    <meta type="category">Books</meta>
    <meta type="password">Original password</meta>
  </head>
  <file subject='[1/3] "z.part1.rar" yEnc (1/2)' poster="Fixture" date="1071674882">
    <groups><group>example.group</group></groups>
    <segments>
      <segment bytes="83" number="2">part-2@example.invalid</segment>
      <segment bytes="155" number="1">part-1@example.invalid</segment>
      <segment bytes="155" number="1">&lt;part-1@example.invalid&gt;</segment>
    </segments>
  </file>
  <file subject='[2/3] "a.vol0+1.par2" yEnc (1/1)'>
    <groups><group>example.group</group></groups>
    <segments><segment number="1">part-vol@example.invalid</segment></segments>
  </file>
  <file subject='[3/3] "z.par2" yEnc (1/1)'>
    <groups><group>example.group</group></groups>
    <segments><segment number="1">part-par2@example.invalid</segment></segments>
  </file>
</nzb>`

func TestNormalizeNZB(t *testing.T) {
	output, err := Normalize([]byte(normalFixture), "Title & subtitle", "new<&password")
	if err != nil {
		t.Fatal(err)
	}
	var doc document
	if err := xml.Unmarshal(output.Bytes, &doc); err != nil {
		t.Fatalf("normalization generated invalid XML: %v", err)
	}
	if doc.XMLName.Space != namespace || len(doc.Files) != 3 {
		t.Fatal("normalization lost the NZB namespace or files")
	}
	names := []string{filename(doc.Files[0].Subject), filename(doc.Files[1].Subject), filename(doc.Files[2].Subject)}
	if !reflect.DeepEqual(names, []string{"z.par2", "a.vol0+1.par2", "z.part1.rar"}) {
		t.Fatal("files were not sorted with the PAR2 index first and remaining files by name")
	}
	if got := doc.Files[2].Segments; len(got) != 2 || got[0].Number != 1 || got[0].ID != "part-1@example.invalid" ||
		got[1].Number != 2 {
		t.Fatal("segments were not sorted and deduplicated")
	}
	meta := make(map[string]string)
	for _, entry := range doc.Head.Meta {
		meta[entry.Type] = entry.Value
	}
	if len(doc.Head.Meta) != 3 || meta["title"] != "Title & subtitle" || meta["category"] != "Books" ||
		meta["password"] != "new<&password" || output.Password != meta["password"] {
		t.Fatal("title/password precedence or metadata preservation was incorrect")
	}
	sum := sha256.Sum256(output.Bytes)
	if output.SHA256 != hex.EncodeToString(sum[:]) {
		t.Fatal("byte hash does not match normalized NZB")
	}

	original, err := Normalize([]byte(normalFixture), "", "")
	if err != nil {
		t.Fatal(err)
	}
	if original.Password != "Original password" || original.MsgsetHash != output.MsgsetHash || original.SHA256 == output.SHA256 {
		t.Fatal("password retention or message-ID hashing did not survive a metadata change")
	}
	if password, err := Password(output.Bytes); err != nil || password != output.Password {
		t.Fatal("could not retrieve the password from serialized NZB")
	}
}

func TestNormalizeRejectsUnusableNZBs(t *testing.T) {
	tests := []string{
		`<html/>`,
		`<nzb xmlns="https://example.invalid/nzb"><file subject="fixture"><segments><segment number="1">part@example.invalid</segment></segments></file></nzb>`,
		`<nzb><file subject="empty"><segments/></file></nzb>`,
		`<nzb><file subject="fixture"><segments><segment number="0">article@example.invalid</segment></segments></file></nzb>`,
		`<nzb><file subject="fixture"><segments><segment number="1">&unknown;</segment></segments></file></nzb>`,
		normalFixture + `<extra/>`,
	}
	for _, input := range tests {
		if _, err := Normalize([]byte(input), "", ""); err == nil {
			t.Error("unusable NZB was accepted")
		}
	}
	if _, err := Normalize([]byte(normalFixture), "", "invalid\x00password"); err == nil {
		t.Fatal("invalid XML control character was accepted")
	}
}

func TestCacheValidatesContentAndPublishesPrivately(t *testing.T) {
	normalized, err := Normalize([]byte(normalFixture), "", "")
	if err != nil {
		t.Fatal(err)
	}
	dataDir := t.TempDir()
	cache := OpenCache(dataDir)
	if _, err := cache.Read(normalized.SHA256); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("missing cache returned %v", err)
	}
	if err := cache.Put("../outside", normalized.Bytes); err == nil {
		t.Fatal("cache accepted a non-hash path")
	}
	if err := cache.Put(normalized.SHA256, []byte("corrupt")); err == nil {
		t.Fatal("cache accepted a hash mismatch")
	}
	if err := cache.Put(normalized.SHA256, normalized.Bytes); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dataDir, "nzb", normalized.SHA256+".nzb")
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatal("cached NZB permissions were not private")
	}
	read, err := OpenCache(dataDir).Read(normalized.SHA256)
	if err != nil || !bytes.Equal(read, normalized.Bytes) {
		t.Fatal("cached NZB was lost after reopening the cache")
	}
	if err := os.WriteFile(path, []byte("corrupt"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := cache.Read(normalized.SHA256); err == nil {
		t.Fatal("cache did not detect corrupted bytes")
	}
	if err := cache.Put(normalized.SHA256, normalized.Bytes); err != nil {
		t.Fatal(err)
	}
	if read, err := cache.Read(normalized.SHA256); err != nil || !bytes.Equal(read, normalized.Bytes) {
		t.Fatal("cache could not replace a corrupted object")
	}
}
