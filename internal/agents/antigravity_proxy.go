package agents

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/HoangP8/tokless/internal/util"
)

const (
	antigravityProxyEnvKey    = "GOOGLE_GEMINI_BASE_URL"
	antigravityCloudCodeKey   = "CLOUD_CODE_URL"
	antigravityProxyFenceHead = "# tokless:headroom begin"
	antigravityProxyFenceFoot = "# tokless:headroom end"
	antigravityShellFenceHead = "# >>> tokless antigravity headroom >>>"
	antigravityShellFenceFoot = "# <<< tokless antigravity headroom <<<"
	antigravityWindowsMarker  = "TOKLESS_ANTIGRAVITY_HEADROOM_MANAGED"
)

func antigravityEnvFile() string {
	return filepath.Join(util.Home(), ".gemini", ".env")
}

func antigravityURL() string { return ProxyEndpointFor("antigravity") }

// antigravityProxyState records the endpoint tokless last wrote, so a later
// TOKLESS_HEADROOM_PROXY_PORT change does not orphan the previous endpoint:
// surfaces still pointing at the recorded URL are recognised as tokless-owned
// and can be migrated or removed, while unrecorded values stay foreign.
type antigravityProxyState struct {
	URL string `json:"url"`
}

func antigravityProxyStateFile() string {
	return filepath.Join(util.ToklessDataDir(), "antigravity-proxy.json")
}

func readAntigravityProxyState() (antigravityProxyState, bool) {
	var state antigravityProxyState
	raw, ok := util.ReadFileSafe(antigravityProxyStateFile())
	if !ok || json.Unmarshal([]byte(raw), &state) != nil || state.URL == "" {
		return state, false
	}
	return state, true
}

func saveAntigravityProxyState() error {
	raw, err := json.Marshal(antigravityProxyState{URL: antigravityURL()})
	if err != nil {
		return err
	}
	return util.WriteFile(antigravityProxyStateFile(), string(raw))
}

// antigravityOwnedURL reports whether v is an endpoint tokless itself wrote:
// the current endpoint, or the one recorded in the ownership stash before a
// proxy port change.
func antigravityOwnedURL(v string) bool {
	if v == "" {
		return false
	}
	if v == antigravityURL() {
		return true
	}
	state, ok := readAntigravityProxyState()
	return ok && v == state.URL
}

// antigravityEnvValue returns the current value of key, preferring the tokless
// fenced block over any un-fenced occurrence.
func antigravityEnvValue(raw, key string) string {
	fenced, unfenced := antigravityEnvValues(raw, key)
	if fenced != "" {
		return fenced
	}
	return unfenced
}

// antigravityFencedValue returns the value of key inside the tokless fence
// only, or "" when the fence does not set it.
func antigravityFencedValue(raw, key string) string {
	fenced, _ := antigravityEnvValues(raw, key)
	return fenced
}

func antigravityEnvValues(raw, key string) (fenced, unfenced string) {
	lines := strings.Split(raw, "\n")
	inFence := false
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == antigravityProxyFenceHead {
			inFence = true
			continue
		}
		if trimmed == antigravityProxyFenceFoot {
			inFence = false
			continue
		}
		name, value, ok := strings.Cut(trimmed, "=")
		if !ok {
			continue
		}
		if strings.TrimSpace(name) != key {
			continue
		}
		v := strings.TrimSpace(value)
		if inFence {
			fenced = v
		} else if unfenced == "" {
			unfenced = v
		}
	}
	return fenced, unfenced
}

func antigravityDotEnvBlock() string {
	u := antigravityURL()
	return antigravityProxyFenceHead + "\n" +
		antigravityProxyEnvKey + "=" + u + "\n" +
		antigravityCloudCodeKey + "=" + u + "\n" +
		antigravityProxyFenceFoot + "\n"
}

func antigravityCanReplace(raw, key, want string) bool {
	v := antigravityEnvValue(raw, key)
	return v == "" || v == want || antigravityOwnedURL(v)
}

// antigravityLegacyShellCleanupPaths covers older shell injection surfaces.
func antigravityLegacyShellCleanupPaths() []string {
	h := util.Home()
	return []string{
		filepath.Join(h, ".zshenv"),
		filepath.Join(h, ".zprofile"),
		filepath.Join(h, ".zshrc"),
		filepath.Join(h, ".bash_profile"),
		filepath.Join(h, ".bashrc"),
		filepath.Join(h, ".profile"),
		filepath.Join(h, ".config", "environment.d", "tokless-antigravity.conf"),
	}
}

func antigravityRemoveShellExports() (removed bool) {
	if util.IsWin {
		return false
	}
	for _, file := range antigravityLegacyShellCleanupPaths() {
		raw, ok := util.ReadFileSafe(file)
		if !ok {
			continue
		}
		if filepath.Base(file) == "tokless-antigravity.conf" {
			want := antigravityProxyEnvKey + "=" + antigravityURL() + "\n" +
				antigravityCloudCodeKey + "=" + antigravityURL() + "\n"
			if raw == want && os.Remove(file) == nil {
				removed = true
			}
			continue
		}
		if !strings.Contains(raw, antigravityShellFenceHead) {
			continue
		}
		next := antigravityRemoveShellBlock(raw)
		if next == raw {
			continue
		}
		next = strings.TrimSuffix(next, "\n")
		if strings.TrimSpace(next) == "" {
			if util.WriteFile(file, "") == nil {
				removed = true
			}
		} else if util.WriteFile(file, next+"\n") == nil {
			removed = true
		}
	}
	return removed
}

func antigravityRemoveShellBlock(raw string) string {
	u := antigravityURL()
	lines := strings.Split(raw, "\n")
	var out []string
	inFence := false
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == antigravityShellFenceHead {
			inFence = true
			continue
		}
		if trimmed == antigravityShellFenceFoot {
			inFence = false
			continue
		}
		if inFence && (trimmed == "export "+antigravityProxyEnvKey+"="+u ||
			trimmed == "export "+antigravityCloudCodeKey+"="+u) {
			continue
		}
		out = append(out, line)
	}
	return strings.Join(out, "\n")
}

func antigravityStripFence(raw string) string {
	return antigravityStripMarkedBlock(raw, antigravityProxyFenceHead, antigravityProxyFenceFoot)
}

func antigravityStripShellBlock(raw string) string {
	return antigravityStripMarkedBlock(raw, antigravityShellFenceHead, antigravityShellFenceFoot)
}

func antigravityStripMarkedBlock(raw, head, foot string) string {
	lines := strings.Split(raw, "\n")
	inFence := false
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == head {
			if inFence {
				return raw
			}
			inFence = true
		} else if trimmed == foot {
			if !inFence {
				return raw
			}
			inFence = false
		}
	}
	if inFence {
		return raw
	}

	var out []string
	inFence = false
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == head {
			inFence = true
			continue
		}
		if trimmed == foot {
			inFence = false
			continue
		}
		if inFence {
			continue
		}
		out = append(out, line)
	}
	return strings.Join(out, "\n")
}

func antigravityWriteDotEnv() (changed bool, err error) {
	file := antigravityEnvFile()
	url := antigravityURL()
	raw, _ := util.ReadFileSafe(file)
	if !antigravityCanReplace(raw, antigravityProxyEnvKey, url) ||
		!antigravityCanReplace(raw, antigravityCloudCodeKey, url) {
		return false, nil
	}
	if antigravityEnvValue(raw, antigravityProxyEnvKey) == url &&
		antigravityEnvValue(raw, antigravityCloudCodeKey) == url {
		return false, nil
	}
	next := antigravityStripFence(raw)
	var sb strings.Builder
	sb.WriteString(strings.TrimSuffix(next, "\n"))
	if sb.Len() > 0 {
		sb.WriteString("\n")
	}
	sb.WriteString(antigravityDotEnvBlock())
	return true, util.WriteFile(file, sb.String())
}

func antigravityApplyProcessEnv() {
	u := antigravityURL()
	if v := os.Getenv(antigravityProxyEnvKey); v == "" || antigravityOwnedURL(v) {
		_ = os.Setenv(antigravityProxyEnvKey, u)
	}
	if v := os.Getenv(antigravityCloudCodeKey); v == "" || antigravityOwnedURL(v) {
		_ = os.Setenv(antigravityCloudCodeKey, u)
	}
}

func antigravityProcessEnvCompatible() bool {
	for _, key := range []string{antigravityProxyEnvKey, antigravityCloudCodeKey} {
		if v := os.Getenv(key); v != "" && !antigravityOwnedURL(v) {
			return false
		}
	}
	return true
}

func antigravityClearProcessEnv() {
	if antigravityOwnedURL(os.Getenv(antigravityCloudCodeKey)) {
		_ = os.Unsetenv(antigravityCloudCodeKey)
	}
	if antigravityOwnedURL(os.Getenv(antigravityProxyEnvKey)) {
		_ = os.Unsetenv(antigravityProxyEnvKey)
	}
}

// antigravityProbeTimeout bounds the PowerShell registry probes below: a hung
// or AV-stalled PowerShell must not block configure/remove/status forever.
const antigravityProbeTimeout = 15 * time.Second

func antigravityRunPowerShell(ps string) util.ExecResult {
	ctx, cancel := context.WithTimeout(context.Background(), antigravityProbeTimeout)
	defer cancel()
	return util.Run("powershell", []string{"-NoProfile", "-Command", ps}, util.RunOptions{Capture: true, Ctx: ctx})
}

// antigravityOwnedPSArray renders the owned endpoints (current, plus the
// stashed pre-port-change one) as a PowerShell array literal.
func antigravityOwnedPSArray() string {
	urls := []string{antigravityURL()}
	if state, ok := readAntigravityProxyState(); ok && state.URL != antigravityURL() {
		urls = append(urls, state.URL)
	}
	parts := make([]string, len(urls))
	for i, u := range urls {
		parts[i] = "'" + strings.ReplaceAll(u, "'", "''") + "'"
	}
	return "@(" + strings.Join(parts, ",") + ")"
}

// antigravityWriteWindowsUserEnv persists both keys to the current-user
// Environment registry so Windows IDE/desktop launches see the proxy.
func antigravityWindowsUserEnvCompatible() bool {
	if !util.IsWin {
		return true
	}
	ps := `$k = [Microsoft.Win32.Registry]::CurrentUser.OpenSubKey('Environment', $false)
if ($null -eq $k) { exit 0 }
$owned = ` + antigravityOwnedPSArray() + `
foreach ($name in @('` + antigravityProxyEnvKey + `','` + antigravityCloudCodeKey + `')) {
  $cur = $k.GetValue($name, $null)
  if ($null -ne $cur -and $owned -notcontains $cur) { $k.Close(); exit 2 }
}
$k.Close()
`
	return antigravityRunPowerShell(ps).Code == 0
}

func antigravityWriteWindowsUserEnv() (bool, bool) {
	if !util.IsWin {
		return false, true
	}
	u := antigravityURL()
	ps := `$ErrorActionPreference='Stop'
$k = [Microsoft.Win32.Registry]::CurrentUser.OpenSubKey('Environment', $true)
if ($null -eq $k) { $k = [Microsoft.Win32.Registry]::CurrentUser.CreateSubKey('Environment') }
$want = @{
  '` + antigravityProxyEnvKey + `' = '` + u + `'
  '` + antigravityCloudCodeKey + `' = '` + u + `'
}
$owned = ` + antigravityOwnedPSArray() + `
$names = @($want.Keys)
foreach ($name in $names) {
  $cur = $k.GetValue($name, $null)
  if ($null -ne $cur -and $owned -notcontains $cur) { $k.Close(); exit 2 }
}
$old = @{}
foreach ($name in $want.Keys) { $old[$name] = $k.GetValue($name, $null) }
$oldMarker = $k.GetValue('` + antigravityWindowsMarker + `', $null)
$mask = 0
if ($oldMarker -match '(^|,)proxy=(\d+)') { $mask = [int]$Matches[2] }
$changed = $false
try {
  foreach ($name in $want.Keys) {
    $cur = $old[$name]
    if ($cur -ne $want[$name]) {
      $k.SetValue($name, $want[$name], [Microsoft.Win32.RegistryValueKind]::String)
      $changed = $true
      if ($name -eq '` + antigravityProxyEnvKey + `') { $mask = $mask -bor 1 }
      if ($name -eq '` + antigravityCloudCodeKey + `') { $mask = $mask -bor 2 }
    }
  }
  $k.SetValue('` + antigravityWindowsMarker + `', ('proxy=' + $mask), [Microsoft.Win32.RegistryValueKind]::String)
} catch {
  foreach ($name in $want.Keys) {
    if ($null -eq $old[$name]) { $k.DeleteValue($name, $false) }
    else { $k.SetValue($name, $old[$name], [Microsoft.Win32.RegistryValueKind]::String) }
  }
  if ($null -eq $oldMarker) { $k.DeleteValue('` + antigravityWindowsMarker + `', $false) }
  else { $k.SetValue('` + antigravityWindowsMarker + `', $oldMarker, [Microsoft.Win32.RegistryValueKind]::String) }
  $k.Close()
  exit 3
}
$k.Close()
if ($changed) { Write-Output 'changed' }
`
	r := antigravityRunPowerShell(ps)
	return r.Code == 0 && strings.Contains(r.Stdout, "changed"), r.Code == 0
}

func antigravityClearWindowsUserEnv() bool {
	if !util.IsWin {
		return false
	}
	ps := `$ErrorActionPreference='Stop'
$k = [Microsoft.Win32.Registry]::CurrentUser.OpenSubKey('Environment', $true)
if ($null -eq $k) { exit 0 }
$names = @('` + antigravityProxyEnvKey + `','` + antigravityCloudCodeKey + `')
$owned = ` + antigravityOwnedPSArray() + `
$changed = $false
$marker = $k.GetValue('` + antigravityWindowsMarker + `', $null)
if ($marker -notmatch '^proxy=(\d+)$') { $k.Close(); exit 0 }
$mask = [int]$Matches[1]
foreach ($name in $names) {
  $cur = $k.GetValue($name, $null)
  $bit = if ($name -eq '` + antigravityProxyEnvKey + `') { 1 } else { 2 }
  if (($mask -band $bit) -ne 0 -and $owned -contains $cur) {
    $k.DeleteValue($name, $false)
    $changed = $true
  }
}
  $k.DeleteValue('` + antigravityWindowsMarker + `', $false)
$k.Close()
if ($changed) { Write-Output 'changed' }
`
	r := antigravityRunPowerShell(ps)
	return r.Code == 0 && strings.Contains(r.Stdout, "changed")
}

// ConfigureAntigravityProxy points agy at headroom on every OS:
func ConfigureAntigravityProxy() (changed bool, file string) {
	file = antigravityEnvFile()
	raw, existed := util.ReadFileSafe(file)
	if !existed && util.Exists(file) {
		return false, file
	}
	if !antigravityProcessEnvCompatible() || !antigravityWindowsUserEnvCompatible() ||
		!antigravityShimCompatible() || !antigravityIDECompatible() ||
		!antigravityCanReplace(raw, antigravityProxyEnvKey, antigravityURL()) ||
		!antigravityCanReplace(raw, antigravityCloudCodeKey, antigravityURL()) {
		return false, file
	}
	dotChanged, err := antigravityWriteDotEnv()
	if err != nil {
		return false, file
	}
	winChanged, winOK := antigravityWriteWindowsUserEnv()
	if !winOK {
		if existed {
			if rollbackErr := util.WriteFile(file, raw); rollbackErr != nil {
				util.L.Err(fmt.Sprintf("antigravity proxy rollback failed: %v", rollbackErr))
			}
		} else {
			if rollbackErr := os.Remove(file); rollbackErr != nil && !os.IsNotExist(rollbackErr) {
				util.L.Err(fmt.Sprintf("antigravity proxy rollback failed: %v", rollbackErr))
			}
		}
		return false, file
	}
	ideWasWired := AntigravityIDEProxyWired()
	ideChanged, err := configureAntigravityIDE()
	if err != nil {
		if winChanged {
			_ = antigravityClearWindowsUserEnv()
		}
		if existed {
			_ = util.WriteFile(file, raw)
		} else {
			_ = os.Remove(file)
		}
		return false, file
	}
	shimChanged, err := installAntigravityShim()
	if err != nil {
		if ideChanged && !ideWasWired {
			_ = removeAntigravityIDE()
		}
		if winChanged {
			_ = antigravityClearWindowsUserEnv()
		}
		if existed {
			_ = util.WriteFile(file, raw)
		} else {
			_ = os.Remove(file)
		}
		return false, file
	}
	antigravityApplyProcessEnv()
	if err := saveAntigravityProxyState(); err != nil {
		util.L.Err(fmt.Sprintf("antigravity proxy ownership record failed: %v", err))
	}
	return dotChanged || winChanged || ideChanged || shimChanged, file
}

// antigravityFenceOwned reports whether either fenced key still holds a
// tokless-owned endpoint (current or stashed pre-port-change).
func antigravityFenceOwned(raw string) bool {
	return antigravityOwnedURL(antigravityFencedValue(raw, antigravityProxyEnvKey)) ||
		antigravityOwnedURL(antigravityFencedValue(raw, antigravityCloudCodeKey))
}

// RemoveAntigravityProxy deletes tokless-owned proxy config when it still matches.
func RemoveAntigravityProxy() bool {
	file := antigravityEnvFile()
	raw, ok := util.ReadFileSafe(file)
	removed := false
	if removeAntigravityShim() {
		removed = true
	}
	if removeAntigravityIDE() {
		removed = true
	}
	// The fence is one tokless-owned block: strip it when either key still
	// holds an owned endpoint, even if the other was edited after wiring.
	if ok && antigravityFenceOwned(raw) {
		next := antigravityStripFence(raw)
		if next != raw {
			next = strings.TrimSuffix(next, "\n")
			written := false
			if strings.TrimSpace(next) == "" {
				written = removeFileIfExists(file)
			} else {
				written = util.WriteFile(file, next+"\n") == nil
			}
			// Report removal only when the owned fence is actually gone.
			if written {
				if after, exists := util.ReadFileSafe(file); !exists || !antigravityFenceOwned(after) {
					removed = true
				}
			}
		}
	}
	if antigravityRemoveShellExports() {
		removed = true
	}
	if antigravityClearWindowsUserEnv() {
		removed = true
	}
	antigravityClearProcessEnv()
	if after, exists := util.ReadFileSafe(file); !exists || !antigravityFenceOwned(after) {
		_ = os.Remove(antigravityProxyStateFile())
	}
	return removed
}

// AntigravityProxyWired reports whether every installed Antigravity surface is managed.
func AntigravityProxyWired() bool {
	raw, ok := util.ReadFileSafe(antigravityEnvFile())
	if !ok {
		return false
	}
	if antigravityEnvValue(raw, antigravityProxyEnvKey) != antigravityURL() ||
		antigravityEnvValue(raw, antigravityCloudCodeKey) != antigravityURL() {
		return false
	}
	hasSurface := false
	if antigravityShimApplicable() {
		hasSurface = true
		if !AntigravityShimWired() {
			return false
		}
	}
	if antigravityIDEApplicable() {
		hasSurface = true
		if !AntigravityIDEProxyWired() {
			return false
		}
	}
	if util.IsWin {
		hasSurface = true
	}
	if !hasSurface {
		// Config-only installs have no launcher or IDE settings surface.
		hasSurface = true
	}
	return hasSurface
}

// AntigravityProxySessionReady is true when process env will route agy through headroom.
func AntigravityProxySessionReady() bool {
	u := antigravityURL()
	return os.Getenv(antigravityCloudCodeKey) == u && os.Getenv(antigravityProxyEnvKey) == u
}

// AntigravityOAuthWired reports whether Antigravity has completed
// Google sign-in on any installed surface.
func AntigravityOAuthWired() bool {
	for _, p := range []string{
		filepath.Join(util.Home(), ".gemini", "antigravity-cli", "jetski_state.pbtxt"),
		filepath.Join(util.Home(), ".gemini", "antigravity-ide", "jetski_state.pbtxt"),
	} {
		if util.Exists(p) {
			return true
		}
	}
	return false
}

func removeFileIfExists(path string) bool {
	if util.Exists(path) {
		if err := removeFileRetry(path); err != nil {
			return false
		}
	}
	return true
}

var osRemove = os.Remove

// removeFileRetry removes path, retrying briefly while a Windows scanner still holds a handle.
func removeFileRetry(path string) error {
	err := osRemove(path)
	for i := 0; err != nil && !os.IsNotExist(err) && i < 5; i++ {
		time.Sleep(50 * time.Millisecond)
		err = osRemove(path)
	}
	return err
}
