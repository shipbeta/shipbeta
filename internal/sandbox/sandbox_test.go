package sandbox

import (
	"context"
	"errors"
	"os"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/shipbeta/shipbeta/internal/parser"
	"github.com/shipbeta/shipbeta/internal/testfiles"
)

func TestMain(m *testing.M) {
	if len(os.Args) > 2 && os.Args[1] == Command {
		if os.Getenv("SHIPBETA_SECRET_KEY") != "" {
			os.Exit(3)
		}
		switch os.Args[2] { // for TestSignals
		case "TERM":
			syscall.Kill(os.Getpid(), syscall.SIGTERM)
			time.Sleep(time.Minute)
		case "KILL":
			syscall.Kill(os.Getpid(), syscall.SIGKILL)
		}
		Main(os.Args[2])
	}
	os.Exit(m.Run())
}

func read(t *testing.T, data []byte) (parser.Info, error) {
	t.Helper()
	name := t.TempDir() + "/build"
	if err := os.WriteFile(name, data, 0o600); err != nil {
		t.Fatal(err)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	return Read(t.Context(), exe, name)
}

func TestReadsLikeTheParser(t *testing.T) {
	t.Setenv("SHIPBETA_SECRET_KEY", "must not reach the reader")
	info, err := read(t, testfiles.Read(t, "apk/classic-1.apk"))
	if err != nil || info.Name != "Sample App" || len(info.IconPNG) == 0 {
		t.Errorf("info = %+v, %v", info, err)
	}
	ipa := testfiles.IPA{Profile: map[string]any{"ProvisionedDevices": []string{"A"}, "ExpirationDate": time.Now().Add(time.Hour)}}.Bytes(t)
	if info, err := read(t, ipa); err != nil || info.Signing != parser.SigningAdHoc || info.DeviceIDs[0] != "A" || info.ProfileExpires.IsZero() {
		t.Errorf("info = %+v, %v", info, err)
	}
	var pe *parser.Error
	if _, err := read(t, []byte("junk")); !errors.As(err, &pe) || !strings.Contains(pe.Msg, "valid IPA or APK") {
		t.Errorf("err = %v", err)
	}
}

func TestMemoryBombIsStopped(t *testing.T) {
	bomb := testfiles.MemoryBomb(t)
	if len(bomb) > 1<<20 {
		t.Fatalf("the bomb is %d bytes, which is hardly small", len(bomb))
	}
	begin := time.Now()
	_, err := read(t, bomb)
	var pe *parser.Error
	if !errors.As(err, &pe) || !strings.Contains(pe.Msg, "too much memory") {
		t.Errorf("err = %v", err)
	}
	t.Logf("stopped after %s", time.Since(begin).Round(time.Millisecond))
}

func TestCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := Read(ctx, "/bin/sleep", "60"); !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v", err)
	}
}

func TestCrashFilesOnlyStopTheReader(t *testing.T) {
	timeout = 4 * time.Second
	defer func() { timeout = 45 * time.Second }()
	for name, data := range testfiles.CrashFiles(t) {
		begin := time.Now()
		_, err := read(t, data)
		var pe *parser.Error
		if !errors.As(err, &pe) {
			t.Errorf("%s (%d bytes): %v", name, len(data), err)
		}
		t.Logf("%s, %d bytes, %s: %v", name, len(data), time.Since(begin).Round(time.Millisecond), pe)
	}
}

// Stopping the server also stops the reader. That says nothing about the file,
// so the build has to be read again later.
func TestSignals(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	var pe *parser.Error
	if _, err := Read(t.Context(), exe, "TERM"); err == nil || errors.As(err, &pe) {
		t.Errorf("asked to stop: %v", err)
	}
	if _, err := Read(t.Context(), exe, "KILL"); !errors.As(err, &pe) { // the system ran out of memory
		t.Errorf("killed: %v", err)
	}
}
