package updateapplylogic

import (
	"strings"
	"testing"
)

const sumA = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

func TestChecksumForReadsSha256sumOutput(t *testing.T) {
	sums := []byte("ffff  ./other.zip\n" + strings.ToUpper(sumA) + "  ./RawRequest-1.2.3-windows-portable.zip\r\n" + sumA[:60] + "aaaa *RawRequest-1.2.3-windows-setup.exe\n")
	got, err := ChecksumFor(sums, "RawRequest-1.2.3-windows-portable.zip")
	if err != nil || got != sumA {
		t.Fatalf("got %q, %v", got, err)
	}
	if got, err := ChecksumFor(sums, "RawRequest-1.2.3-windows-setup.exe"); err != nil || got != sumA[:60]+"aaaa" {
		t.Fatalf("binary-mode line: got %q, %v", got, err)
	}
}

func TestChecksumForRefusesWhatItCannotTrust(t *testing.T) {
	for name, sums := range map[string]string{
		"not listed":       sumA + "  ./something-else.zip\n",
		"empty file":       "",
		"an error page":    "<html>Not Found</html>",
		"too short a hash": "abc123  ./app.zip\n",
		"not hex":          strings.Repeat("z", 64) + "  ./app.zip\n",
		"name is a prefix": sumA + "  ./app.zip.sig\n",
	} {
		if got, err := ChecksumFor([]byte(sums), "app.zip"); err == nil {
			t.Errorf("%s: accepted %q", name, got)
		}
	}
}

func TestAssetNamesMatchWhatReleasesPublish(t *testing.T) {
	for _, c := range []struct {
		goos string
		kind Kind
		want string
	}{
		{"darwin", KindArchive, "RawRequest-v1.2.3-macos-universal.tar.gz"},
		{"windows", KindArchive, "RawRequest-1.2.3-windows-portable.zip"},
		{"windows", KindInstaller, "RawRequest-1.2.3-windows-setup.exe"},
	} {
		for _, version := range []string{"1.2.3", "v1.2.3", " v1.2.3 "} {
			got, err := AssetName(c.goos, version, c.kind)
			if err != nil || got != c.want {
				t.Errorf("%s %q %q: got %q, %v", c.goos, c.kind, version, got, err)
			}
		}
	}
	for _, bad := range []struct {
		goos string
		kind Kind
	}{{"linux", KindArchive}, {"darwin", KindInstaller}} {
		if _, err := AssetName(bad.goos, "1.2.3", bad.kind); err == nil {
			t.Errorf("%s %q should not have an update file", bad.goos, bad.kind)
		}
	}
	if _, err := AssetName("windows", " ", KindArchive); err == nil {
		t.Error("an empty version should be refused")
	}
}

func TestReleaseAssetURL(t *testing.T) {
	got := ReleaseAssetURL("https://github.com/", "o", "r", "1.2.3", ChecksumsAsset)
	if got != "https://github.com/o/r/releases/download/v1.2.3/SHA256SUMS.txt" {
		t.Fatal(got)
	}
	if TempArtifactPattern("https://x/RawRequest-1.2.3-windows-setup.exe") != "rawrequest-update-artifact-*.exe" {
		t.Fatal("a downloaded setup program must keep its .exe ending, or Windows will not run it")
	}
}
