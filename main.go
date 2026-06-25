package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

const (
	baseDir     = ".c-switch"
	versionsDir = "versions"
	currentLink = "current"
	profilesDir = "profiles"
)

type Download struct {
	Platform string `json:"platform"`
	URL      string `json:"url"`
}

type VersionEntry struct {
	Version   string                `json:"version"`
	Downloads map[string][]Download `json:"downloads"`
}

type KnownGood struct {
	Versions []VersionEntry `json:"versions"`
}

type LastKnown struct {
	Channels map[string]struct {
		Version   string                `json:"version"`
		Downloads map[string][]Download `json:"downloads"`
	} `json:"channels"`
}

func getHome() string {
	if home := os.Getenv("HOME"); home != "" {
		return home
	}
	return os.Getenv("USERPROFILE")
}

func paths() (base, versions, current, profiles string) {
	home := getHome()
	base = filepath.Join(home, baseDir)
	versions = filepath.Join(base, versionsDir)
	current = filepath.Join(base, currentLink)
	profiles = filepath.Join(base, profilesDir)
	return
}

func ensureDirs() error {
	base, versions, _, profiles := paths()
	for _, d := range []string{base, versions, profiles} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			return err
		}
	}
	return nil
}

func downloadFile(url, dest string) error {
	resp, err := http.Get(url)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	out, err := os.Create(dest)
	if err != nil {
		return err
	}
	defer out.Close()
	_, err = io.Copy(out, resp.Body)
	return err
}

func extractZip(zipPath, targetDir string) error {
	os.MkdirAll(targetDir, 0o755)
	return exec.Command("unzip", "-q", zipPath, "-d", targetDir).Run()
}

func extractDeb(debPath, targetDir string) error {
	os.MkdirAll(targetDir, 0o755)
	if err := exec.Command("ar", "x", debPath, "--output="+targetDir).Run(); err != nil {
		return fmt.Errorf("ar failed: %w", err)
	}

	files, _ := filepath.Glob(filepath.Join(targetDir, "data.tar.*"))
	if len(files) == 0 {
		return fmt.Errorf("data.tar.* not found")
	}
	dataTar := files[0]

	tarArgs := []string{"-xf", dataTar, "-C", targetDir}
	if strings.HasSuffix(dataTar, ".xz") {
		tarArgs = []string{"-xJf", dataTar, "-C", targetDir}
	}
	return exec.Command("tar", tarArgs...).Run()
}

func getChromeURL(version string) (string, error) {
	resp, err := http.Get("https://googlechromelabs.github.io/chrome-for-testing/last-known-good-versions-with-downloads.json")
	if err == nil {
		defer resp.Body.Close()
		var data LastKnown
		if json.NewDecoder(resp.Body).Decode(&data) == nil {
			for _, ch := range data.Channels {
				if strings.HasPrefix(ch.Version, version) || ch.Version == version {
					for _, d := range ch.Downloads["chrome"] {
						if d.Platform == "linux64" {
							return d.URL, nil
						}
					}
				}
			}
		}
	}

	resp, err = http.Get("https://googlechromelabs.github.io/chrome-for-testing/known-good-versions-with-downloads.json")
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	var data KnownGood
	if err := json.NewDecoder(resp.Body).Decode(&data); err != nil {
		return "", err
	}

	for _, v := range data.Versions {
		if v.Version == version || strings.HasPrefix(v.Version, version+".") {
			for _, d := range v.Downloads["chrome"] {
				if d.Platform == "linux64" {
					return d.URL, nil
				}
			}
		}
	}
	return "", fmt.Errorf("version %s not found", version)
}

func createLauncher(version, chromeBin, targetDir string) error {
	launcherPath := filepath.Join(targetDir, "google-chrome")

	content := fmt.Sprintf(`#!/bin/sh
# c-switch launcher for Chrome %s
exec "%s" \
  --user-data-dir="$HOME/.c-switch/profiles/%s" \
  --no-first-run \
  --disable-update \
  --disable-sync \
  --disable-setuid-sandbox \
  --no-sandbox \
  "$@"
`, version, chromeBin, version)

	if err := os.WriteFile(launcherPath, []byte(content), 0o755); err != nil {
		return err
	}
	return os.Chmod(launcherPath, 0o755)
}

func installVersion(versionInput string) error {
	if err := ensureDirs(); err != nil {
		return err
	}
	_, versions, _, _ := paths()

	fullVersion := versionInput
	if !strings.Contains(versionInput, ".") {
		url, err := getChromeURL(versionInput)
		if err != nil {
			return fmt.Errorf("could not resolve major %s: %w", versionInput, err)
		}
		parts := strings.Split(url, "/")
		fullVersion = parts[len(parts)-3]
		fmt.Printf("Resolved %s → %s\n", versionInput, fullVersion)
	}

	targetDir := filepath.Join(versions, fullVersion)
	if _, err := os.Stat(targetDir); err == nil {
		return fmt.Errorf("version %s already installed", fullVersion)
	}

	url, err := getChromeURL(fullVersion)
	if err != nil {
		return fmt.Errorf("no download URL for %s", fullVersion)
	}

	fmt.Printf("Downloading Chrome %s...\n", fullVersion)
	zipPath := "/tmp/chrome-" + fullVersion + ".zip"
	if err := downloadFile(url, zipPath); err != nil {
		return fmt.Errorf("download failed: %w", err)
	}
	defer os.Remove(zipPath)

	if err := extractZip(zipPath, targetDir); err != nil {
		return fmt.Errorf("extraction failed: %w", err)
	}

	chromeBin := filepath.Join(targetDir, "chrome-linux64", "chrome")
	if err := createLauncher(fullVersion, chromeBin, targetDir); err != nil {
		return err
	}

	fmt.Printf("✅ Chrome %s installed!\n", fullVersion)
	fmt.Printf("   Run with: ./c-switch run\n")
	return nil
}

func findVersion(versionInput string) (string, error) {
	_, versions, _, _ := paths()
	entries, err := os.ReadDir(versions)
	if err != nil {
		return "", err
	}

	for _, e := range entries {
		if e.IsDir() {
			name := e.Name()
			if name == versionInput || strings.HasPrefix(name, versionInput+".") || strings.HasPrefix(versionInput, name) {
				return name, nil
			}
		}
	}
	return "", fmt.Errorf("version %s not found", versionInput)
}

func useVersion(versionInput string) error {
	_, versions, current, _ := paths()

	version, err := findVersion(versionInput)
	if err != nil {
		return err
	}

	target := filepath.Join(versions, version)
	os.Remove(current)
	if err := os.Symlink(target, current); err != nil {
		return err
	}
	fmt.Printf("✅ Now using Chrome %s\n", version)
	return nil
}

func runCurrent(args []string) error {
	_, _, current, _ := paths()

	launcher := filepath.Join(current, "google-chrome")
	if _, err := os.Stat(launcher); os.IsNotExist(err) {
		return fmt.Errorf("no current version set. Use 'c-switch use <version>' first")
	}

	cmd := exec.Command(launcher, args...)
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	return cmd.Run()
}

func listVersions() {
	_, versions, current, _ := paths()
	entries, err := os.ReadDir(versions)
	if err != nil {
		fmt.Println("No versions installed yet.")
		return
	}
	fmt.Println("Installed versions:")
	for _, e := range entries {
		if e.IsDir() {
			mark := " "
			if link, _ := os.Readlink(current); link == filepath.Join(versions, e.Name()) {
				mark = "*"
			}
			fmt.Printf("%s %s\n", mark, e.Name())
		}
	}
}

func main() {
	if len(os.Args) < 2 {
		fmt.Println(`Usage: c-switch <command> [args]
  install <version>   (e.g. 120 or 120.0.6046.0)
  use <version>       (supports partial match like 120)
  run [arguments]     ← Opens the current Chrome (you can pass flags/URLs)
  list
  current`)
		return
	}

	switch os.Args[1] {
	case "install":
		if len(os.Args) < 3 {
			fmt.Println("Error: version required")
			return
		}
		if err := installVersion(os.Args[2]); err != nil {
			fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		}
	case "use":
		if len(os.Args) < 3 {
			fmt.Println("Error: version required")
			return
		}
		if err := useVersion(os.Args[2]); err != nil {
			fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		}
	case "run":
		if err := runCurrent(os.Args[2:]); err != nil {
			fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		}
	case "list":
		listVersions()
	case "current":
		_, _, current, _ := paths()
		if target, err := os.Readlink(current); err == nil {
			fmt.Println("Current:", filepath.Base(target))
		} else {
			fmt.Println("No current version set. Use 'c-switch use <version>'")
		}
	default:
		fmt.Println("Unknown command. Available: install, use, run, list, current")
	}
}
