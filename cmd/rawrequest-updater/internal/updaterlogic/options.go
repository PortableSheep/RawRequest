package updaterlogic

import (
	"errors"
	"strings"
)

type Options struct {
	InstallPath  string
	ArtifactURL  string
	ArtifactPath string
	// InstallerPath is a downloaded Windows setup program to run instead of
	// replacing files from an archive.
	InstallerPath string
	ExpectedSHA   string
}

func ValidateOptions(o Options) error {
	if strings.TrimSpace(o.InstallPath) == "" {
		return errors.New("missing --install-path")
	}

	hasURL := strings.TrimSpace(o.ArtifactURL) != ""
	hasPath := strings.TrimSpace(o.ArtifactPath) != ""

	if strings.TrimSpace(o.InstallerPath) != "" {
		if hasURL || hasPath {
			return errors.New("--installer-path cannot be combined with an artifact")
		}
		// This program is about to be run with administrator rights.
		if strings.TrimSpace(o.ExpectedSHA) == "" {
			return errors.New("--installer-path needs --sha256")
		}
		return nil
	}

	if !hasURL && !hasPath {
		return errors.New("missing --artifact-url (or --artifact-path)")
	}
	if hasURL && hasPath {
		return errors.New("provide only one of --artifact-url or --artifact-path")
	}

	return nil
}

type ArtifactFormat int

const (
	ArtifactZip ArtifactFormat = iota
	ArtifactTarGz
)

func ArtifactLabel(o Options) string {
	if strings.TrimSpace(o.ArtifactPath) != "" {
		return o.ArtifactPath
	}
	return o.ArtifactURL
}

func ArtifactFormatsForLabel(label string) []ArtifactFormat {
	trimmed := strings.TrimSpace(label)
	if trimmed == "" {
		return []ArtifactFormat{ArtifactZip, ArtifactTarGz}
	}

	lower := strings.ToLower(trimmed)

	if strings.HasSuffix(lower, ".zip") {
		return []ArtifactFormat{ArtifactZip}
	}
	if strings.HasSuffix(lower, ".tar.gz") || strings.HasSuffix(lower, ".tgz") {
		return []ArtifactFormat{ArtifactTarGz}
	}

	return []ArtifactFormat{ArtifactZip, ArtifactTarGz}
}

// InstallerParameters are what the setup program is started with: no
// windows, into the folder the app is already in. NSIS wants /D last and
// unquoted, even when the path has spaces.
func InstallerParameters(installPath string) string {
	dir := strings.TrimRight(strings.TrimSpace(installPath), `\/`)
	if dir == "" {
		return "/S"
	}
	return "/S /D=" + dir
}
