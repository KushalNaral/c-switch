package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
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
func green(s string) string  { return "\033[32m" + s + "\033[0m" }
func yellow(s string) string { return "\033[33m" + s + "\033[0m" }
func red(s string) string    { return "\033[31m" + s + "\033[0m" }
func matchVersion(full, input string) bool {
	if full == input {
		return true
	}
	if !strings.Contains(input, ".") {
		return strings.HasPrefix(full, input+".")
	}
	return strings.HasPrefix(full, input) || strings.HasPrefix(input, full)
}

// Modern Chrome (113+)
func getModernChromeURL(version string) (string, error) {
	// last-known-good
	resp, err := http.Get("https://googlechromelabs.github.io/chrome-for-testing/last-known-good-versions-with-downloads.json")
	if err == nil {
		defer resp.Body.Close()
		var data LastKnown
		if json.NewDecoder(resp.Body).Decode(&data) == nil {
			for _, ch := range data.Channels {
				if matchVersion(ch.Version, version) {
					for _, d := range ch.Downloads["chrome"] {
						if d.Platform == "linux64" {
							return d.URL, nil
						}
					}
				}
			}
		}
	}
	// known-good fallback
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
		if matchVersion(v.Version, version) {
			for _, d := range v.Downloads["chrome"] {
				if d.Platform == "linux64" {
					return d.URL, nil
				}
			}
		}
	}
	return "", fmt.Errorf("version not found")
}

// Old versions via Slimjet archive (good for <113 and even older)
func getSlimjetChromeDebURL(version string) (string, error) {
	url := fmt.Sprintf("https://www.slimjet.com/chrome/download-chrome.php?file=files%%2F%s%%2Fgoogle-chrome-stable_current_amd64.deb", version)
	resp, err := http.Head(url)
	if err == nil && resp.StatusCode == 200 {
		return url, nil
	}
	// Try alternative path for some older versions
	url2 := fmt.Sprintf("https://www.slimjet.com/chrome/download-chrome.php?file=lnx%%2Fchrome64_%s.deb", version)
	resp, err = http.Head(url2)
	if err == nil && resp.StatusCode == 200 {
		return url2, nil
	}
	return "", fmt.Errorf("old version %s not found in Slimjet archive", version)
}

func getOldChromeDebURL(version string) (string, error) {
	googleURL := fmt.Sprintf(
		"https://dl.google.com/linux/chrome/deb/pool/main/g/google-chrome-stable/google-chrome-stable_%s-1_amd64.deb",
		version,
	)

	if resp, err := http.Head(googleURL); err == nil {
		if resp.StatusCode == http.StatusOK {
			return googleURL, nil
		}
	}

	return getSlimjetURL(version)
}

var slimjetVersions = map[string]string{
	"104": "104.0.5112.102",
	"103": "103.0.5060.53",
	"102": "102.0.5005.63",
	"90":  "90.0.4430.72",
	"86":  "86.0.4240.75",
	"84":  "84.0.4147.135",
	"83":  "83.0.4103.116",
	"81":  "81.0.4044.92",
	"80":  "80.0.3987.149",
	"79":  "79.0.3945.88",
	"78":  "78.0.3904.97",
	"76":  "76.0.3809.100",
	"75":  "75.0.3770.80",
	"71":  "71.0.3578.80",
	"70":  "70.0.3538.77",
}

func getSlimjetURL(version string) (string, error) {
	if full, ok := slimjetVersions[version]; ok {
		return fmt.Sprintf(
			"https://www.slimjet.com/chrome/download-chrome.php?file=linux/chrome64_%s.deb",
			full,
		), nil
	}

	for _, full := range slimjetVersions {
		if matchVersion(full, version) {
			return fmt.Sprintf(
				"https://www.slimjet.com/chrome/download-chrome.php?file=linux/chrome64_%s.deb",
				full,
			), nil
		}
	}

	return "", fmt.Errorf("version %s not found in embedded Slimjet archive", version)
}

func getChromeURL(version string) (string, error) {
	majorStr := strings.Split(version, ".")[0]
	major, _ := strconv.Atoi(majorStr)

	switch {
	case major >= 113:
		return getModernChromeURL(version)

	case major >= 70:
		return getOldChromeDebURL(version)

	default:
		return "", fmt.Errorf("versions before 70 are not supported")
	}
}

func downloadWithProgress(url, dest string) error {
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
	total := resp.ContentLength
	if total <= 0 {
		_, err = io.Copy(out, resp.Body)
		return err
	}
	bar := NewProgressBar(total)
	_, err = io.Copy(io.MultiWriter(out, bar), resp.Body)
	bar.Finish()
	return err
}

type ProgressBar struct {
	total   int64
	current int64
}

func NewProgressBar(total int64) *ProgressBar {
	return &ProgressBar{total: total}
}

func (p *ProgressBar) Write(b []byte) (n int, err error) {
	n = len(b)
	p.current += int64(n)
	percent := float64(p.current) / float64(p.total) * 100
	barWidth := int(percent * 0.4)
	fmt.Printf("\rDownloading: [%-40s] %6.2f%% %s / %s",
		strings.Repeat("█", barWidth)+strings.Repeat("░", 40-barWidth),
		percent,
		humanBytes(p.current),
		humanBytes(p.total))
	return
}

func (p *ProgressBar) Finish() {
	fmt.Println()
}

func humanBytes(b int64) string {
	const unit = 1024
	if b < unit {
		return fmt.Sprintf("%d B", b)
	}
	div, exp := int64(unit), 0
	for n := b / unit; n >= unit; n /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %cB", float64(b)/float64(div), "KMGTPE"[exp])
}

func extractZip(zipPath, targetDir string) error {
	os.MkdirAll(targetDir, 0o755)
	return exec.Command("unzip", "-q", zipPath, "-d", targetDir).Run()
}

func extractDeb(debPath, targetDir string) error {
	os.MkdirAll(targetDir, 0o755)
	if err := exec.Command("ar", "x", debPath, "--output="+targetDir).Run(); err != nil {
		return err
	}
	files, _ := filepath.Glob(filepath.Join(targetDir, "data.tar.*"))
	if len(files) == 0 {
		return fmt.Errorf("data.tar.* not found")
	}
	dataTar := files[0]
	args := []string{"-xf", dataTar, "-C", targetDir}
	if strings.HasSuffix(dataTar, ".xz") {
		args = []string{"-xJf", dataTar, "-C", targetDir}
	}
	return exec.Command("tar", args...).Run()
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
	_, versionsDirPath, _, _ := paths()
	fullVersion := versionInput
	isOld := false
	if !strings.Contains(versionInput, ".") {
		fmt.Printf("Resolving %s...\n", versionInput)
		url, err := getChromeURL(versionInput)
		if err != nil {
			return fmt.Errorf("could not resolve %s: %w", versionInput, err)
		}
		if strings.Contains(url, "slimjet") || strings.HasSuffix(url, ".deb") {
			isOld = true
		}
		// For modern versions, extract full version from URL if needed
		if !isOld {
			parts := strings.Split(url, "/")
			if len(parts) > 3 {
				fullVersion = parts[len(parts)-3]
			}
		} else {
			// For old versions from Slimjet/Google, use the input as fullVersion (user should provide full for best match)
			fullVersion = versionInput
		}
		fmt.Printf("Resolved → %s\n", fullVersion)
	}
	targetDir := filepath.Join(versionsDirPath, fullVersion)
	if _, err := os.Stat(targetDir); err == nil {
		return fmt.Errorf("version %s already installed", fullVersion)
	}
	url, err := getChromeURL(fullVersion)
	if err != nil {
		return err
	}
	fmt.Printf("Downloading Chrome %s...\n", fullVersion)
	tmpPath := "/tmp/chrome-" + fullVersion + ".tmp"
	if err := downloadWithProgress(url, tmpPath); err != nil {
		os.Remove(tmpPath)
		return fmt.Errorf("download failed: %w", err)
	}
	defer os.Remove(tmpPath)
	fmt.Println("Extracting...")
	if strings.Contains(url, ".deb") || strings.Contains(url, "slimjet") {
		if err := extractDeb(tmpPath, targetDir); err != nil {
			return fmt.Errorf("deb extraction failed: %w", err)
		}
		chromeBin := filepath.Join(targetDir, "opt", "google", "chrome", "chrome")
		if err := createLauncher(fullVersion, chromeBin, targetDir); err != nil {
			return err
		}
	} else {
		if err := extractZip(tmpPath, targetDir); err != nil {
			return fmt.Errorf("zip extraction failed: %w", err)
		}
		chromeBin := filepath.Join(targetDir, "chrome-linux64", "chrome")
		if err := createLauncher(fullVersion, chromeBin, targetDir); err != nil {
			return err
		}
	}
	fmt.Println(green("✅ Chrome " + fullVersion + " installed successfully!"))
	fmt.Println(yellow(" Run with: c-switch run"))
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
			if name == versionInput || matchVersion(name, versionInput) {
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
	fmt.Println(green("✅ Now using Chrome " + version))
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
				mark = green("*")
			}
			fmt.Printf("%s %s\n", mark, e.Name())
		}
	}
}

func removeVersion(versionInput string) error {
	_, versions, current, _ := paths()
	var toRemove []string
	if versionInput == "all" {
		entries, _ := os.ReadDir(versions)
		for _, e := range entries {
			if e.IsDir() {
				toRemove = append(toRemove, e.Name())
			}
		}
	} else {
		v, err := findVersion(versionInput)
		if err != nil {
			return err
		}
		toRemove = append(toRemove, v)
	}
	if len(toRemove) == 0 {
		return fmt.Errorf("nothing to remove")
	}
	fmt.Println(yellow("The following versions will be removed:"))
	for _, v := range toRemove {
		fmt.Println(" -", v)
	}
	fmt.Print("Confirm? (y/N): ")
	reader := bufio.NewReader(os.Stdin)
	resp, _ := reader.ReadString('\n')
	resp = strings.TrimSpace(strings.ToLower(resp))
	if resp != "y" && resp != "yes" {
		fmt.Println("Cancelled.")
		return nil
	}
	currentTarget, _ := os.Readlink(current)
	for _, v := range toRemove {
		dir := filepath.Join(versions, v)
		if err := os.RemoveAll(dir); err == nil {
			fmt.Println(green("Removed:"), v)
			if filepath.Join(versions, v) == currentTarget {
				os.Remove(current)
			}
		}
	}
	return nil
}

func printUsage() {
	fmt.Println(`c-switch - Chrome Version Switcher (48+ supported)
Usage: c-switch <command> [args]
Commands:
  install <version> Install (e.g. 120, 100.0.4896.127, 70.0.3538.77)
  use <version> Switch to installed version
  run [flags/URLs] Launch current Chrome
  list List installed versions
  current Show active version
  remove <version|all> Remove version(s) (interactive)
Note: For versions <113 use full version e.g. 70.0.3538.77 from Slimjet page. Uses Google for 113+, Slimjet/Google mirrors for older.`)
}

func main() {
	if len(os.Args) < 2 {
		printUsage()
		return
	}
	switch os.Args[1] {
	case "install":
		if len(os.Args) < 3 {
			fmt.Println(red("Error: version required"))
			return
		}
		if err := installVersion(os.Args[2]); err != nil {
			fmt.Fprintf(os.Stderr, "%s\n", red("Error: "+err.Error()))
		}
	case "use":
		if len(os.Args) < 3 {
			fmt.Println(red("Error: version required"))
			return
		}
		if err := useVersion(os.Args[2]); err != nil {
			fmt.Fprintf(os.Stderr, "%s\n", red("Error: "+err.Error()))
		}
	case "run":
		if err := runCurrent(os.Args[2:]); err != nil {
			fmt.Fprintf(os.Stderr, "%s\n", red("Error: "+err.Error()))
		}
	case "list":
		listVersions()
	case "current":
		_, _, current, _ := paths()
		if target, err := os.Readlink(current); err == nil {
			fmt.Println("Current:", filepath.Base(target))
		} else {
			fmt.Println("No current version set.")
		}
	case "remove":
		if len(os.Args) < 3 {
			fmt.Println(red("Error: version or 'all' required"))
			return
		}
		if err := removeVersion(os.Args[2]); err != nil {
			fmt.Fprintf(os.Stderr, "%s\n", red("Error: "+err.Error()))
		}
	default:
		fmt.Println(red("Unknown command"))
		printUsage()
	}
}
