package cli

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mathisarends/fitbitctl/internal/googlehealth"
)

func TestExportTCXValidatesJSONOutputAndResponseSize(t *testing.T) {
	const maxBytes = 50 << 20
	const opening = "<TrainingCenterDatabase>"
	const closing = "</TrainingCenterDatabase>"
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		calls.Add(1)
		size := maxBytes
		if strings.Contains(request.URL.Path, "/oversize:") {
			size += 6
		}
		_, _ = io.WriteString(writer, opening)
		if _, err := io.CopyN(writer, spaces{}, int64(size-len(opening)-len(closing))); err == nil {
			_, _ = io.WriteString(writer, closing)
		}
	}))
	defer server.Close()

	dir := t.TempDir()
	path := filepath.Join(dir, "activity.tcx")
	tokenPath := filepath.Join(dir, "token.json")
	if err := googlehealth.NewFileTokenStore(tokenPath).Save(t.Context(), &googlehealth.Token{AccessToken: "test", Expiry: time.Now().Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	args := []string{"--json", "--client-id=test", "--client-secret=test", "--api-url=" + server.URL, "--token-path=" + tokenPath, "exercise", "export-tcx"}
	stdout, stderr, code := runCLI(t, append(args, "boundary")...)
	if code != 2 || stdout != "" || !strings.Contains(stderr, "--json requires --output") || calls.Load() != 0 {
		t.Fatalf("code=%d stdout=%q stderr=%q calls=%d", code, stdout, stderr, calls.Load())
	}

	stdout, stderr, code = runCLI(t, append(args, "boundary", "--output="+path)...)
	if code != 0 || stderr != "" || !strings.Contains(stdout, `"bytes": 52428800`) {
		t.Fatalf("code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}
	file, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	tail := make([]byte, len(closing))
	_, readErr := file.ReadAt(tail, maxBytes-int64(len(closing)))
	_ = file.Close()
	if readErr != nil || string(tail) != closing {
		t.Fatalf("closing tag=%q, err=%v", tail, readErr)
	}

	const previous = "<previous/>"
	if err := os.WriteFile(path, []byte(previous), 0o600); err != nil {
		t.Fatal(err)
	}
	stdout, stderr, code = runCLI(t, append(args, "oversize", "--output="+path)...)
	if code != 1 || stdout != "" || !strings.Contains(stderr, "exceeds the 50 MiB limit") {
		t.Fatalf("code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}
	contents, err := os.ReadFile(path)
	if err != nil || string(contents) != previous {
		t.Fatalf("existing destination length=%d, err=%v", len(contents), err)
	}
}

type spaces struct{}

func (spaces) Read(buffer []byte) (int, error) {
	for i := range buffer {
		buffer[i] = ' '
	}
	return len(buffer), nil
}
