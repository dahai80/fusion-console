package server

// Attachment segment reads now stream from the Core Artifact Blob Store by
// artifact_id; the encoding/boundary rules below are unchanged legacy
// behavior, re-anchored on the store-backed reader.

import (
	"encoding/base64"
	"net/http/httptest"
	"strings"
	"testing"
)

// storeFixture wires a Server at a fake artifact store preloaded with blobs.
func storeFixture(t *testing.T, blobs map[string][]byte) (*Server, func()) {
	t.Helper()
	sock, _, storeBlobs, stop := startFakeArtifactStore(t)
	for id, b := range blobs {
		storeBlobs[id] = b
	}
	cfgDir := t.TempDir()
	s := artifactStoreServer(t, sock)
	s.cfgDir = cfgDir
	return s, stop
}

func TestReadArtifactSegmentChunksAndEof(t *testing.T) {
	s, stop := storeFixture(t, map[string][]byte{"1-note": []byte(strings.Repeat("a", 100))})
	defer stop()

	seg, err := s.readArtifactSegment(t.Context(), "1-note", 0, 40)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if seg.BytesRead != 40 || seg.NextOffset != 40 || seg.EOF {
		t.Fatalf("first segment: read=%d next=%d eof=%v", seg.BytesRead, seg.NextOffset, seg.EOF)
	}
	if seg.Content != strings.Repeat("a", 40) || seg.Encoding != "text" {
		t.Fatalf("first segment content wrong: enc=%s len=%d", seg.Encoding, len(seg.Content))
	}

	seg, err = s.readArtifactSegment(t.Context(), "1-note", 40, 0) // 0 -> default 64 KB
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if seg.BytesRead != 60 || seg.NextOffset != 100 || !seg.EOF {
		t.Fatalf("last segment: read=%d next=%d eof=%v", seg.BytesRead, seg.NextOffset, seg.EOF)
	}
}

func TestReadArtifactSegmentUtf8Boundary(t *testing.T) {
	// Chinese text: each char is 3 bytes, so 64-byte chunks split chars at
	// every segment edge. Segments must come back as text, never base64.
	content := strings.Repeat("前沿模型注意力机制研究摘要。", 20)
	s, stop := storeFixture(t, map[string][]byte{"5-cn": []byte(content)})
	defer stop()

	total := int64(len(content))
	offset := int64(0)
	segments := 0
	for {
		seg, err := s.readArtifactSegment(t.Context(), "5-cn", offset, 64)
		if err != nil {
			t.Fatalf("read at %d: %v", offset, err)
		}
		if seg.Encoding != "text" {
			t.Fatalf("segment at %d: encoding=%s, want text (utf-8 boundary split)", seg.Offset, seg.Encoding)
		}
		segments++
		if seg.NextOffset <= seg.Offset && !seg.EOF {
			t.Fatalf("segment at %d: next_offset %d does not advance", seg.Offset, seg.NextOffset)
		}
		offset = seg.NextOffset
		if seg.EOF {
			break
		}
		if segments > 2000 {
			t.Fatal("segment walk did not terminate")
		}
	}
	if offset != total {
		t.Fatalf("walk ended at %d, total=%d", offset, total)
	}
}

func TestReadArtifactSegmentBinaryIsBase64(t *testing.T) {
	raw := []byte{0xff, 0xfe, 0x00, 0x01}
	s, stop := storeFixture(t, map[string][]byte{"2-bin": raw})
	defer stop()
	seg, err := s.readArtifactSegment(t.Context(), "2-bin", 0, 64)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if seg.Encoding != "base64" {
		t.Fatalf("encoding = %s, want base64", seg.Encoding)
	}
	decoded, decErr := base64.StdEncoding.DecodeString(seg.Content)
	if decErr != nil || string(decoded) != string(raw) {
		t.Fatalf("base64 round-trip failed: %v", decErr)
	}
}

func TestReadArtifactSegmentRejectsBadAndMissing(t *testing.T) {
	sock, _, _, stop := startFakeArtifactStore(t)
	defer stop()
	s := artifactStoreServer(t, sock)
	// Path separators and traversal are rejected by the id charset.
	if _, err := s.readArtifactSegment(t.Context(), "../../secrets", 0, 64); err == nil {
		t.Fatal("traversal id must fail")
	}
	if _, err := s.readArtifactSegment(t.Context(), "", 0, 64); err == nil {
		t.Fatal("empty id must fail")
	}
	if _, err := s.readArtifactSegment(t.Context(), "ghost-artifact", 0, 64); err == nil {
		t.Fatal("missing artifact must fail")
	}
}

func TestReadArtifactSegmentNegativeOffsetClamped(t *testing.T) {
	s, stop := storeFixture(t, map[string][]byte{"3-x": []byte("hello")})
	defer stop()
	seg, err := s.readArtifactSegment(t.Context(), "3-x", -5, 64)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if seg.Offset != 0 || seg.Content != "hello" {
		t.Fatalf("offset=%d content=%q", seg.Offset, seg.Content)
	}
}

func TestHandleAttachmentReadHTTP(t *testing.T) {
	s, stop := storeFixture(t, map[string][]byte{"4-x": []byte("abcdef")})
	defer stop()
	req := httptest.NewRequest("GET", "/api/attachments/read?artifact_id=4-x&offset=2&max_bytes=3", nil)
	rec := httptest.NewRecorder()
	s.handleAttachmentRead(rec, req)
	if rec.Code != 200 {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
}
