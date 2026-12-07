package config

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"
)

type Paths struct {
	Home    string
	DataDir string
	LogDir  string
	DBPath  string
}

func DefaultPaths() Paths {
	return defaultPaths(envSource{lookup: os.LookupEnv}.get("CTR_GO_HOME"))
}

func defaultPaths(home string) Paths {
	if strings.TrimSpace(home) == "" {
		userHome, _ := os.UserHomeDir()
		home = filepath.Join(userHome, ".codex-tg")
	}
	return Paths{
		Home:    home,
		DataDir: filepath.Join(home, "data"),
		LogDir:  filepath.Join(home, "logs"),
		DBPath:  filepath.Join(home, "data", "state.sqlite"),
	}
}

func (p Paths) Ensure() error {
	for _, dir := range []string{p.Home, p.DataDir, p.LogDir} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
	}
	return nil
}

type Config struct {
	BoardChatCWD   string
	BoardChatModel string
	BoardChatName  string
	BoardFixName   string

	Paths                     Paths
	CodexBin                  string
	AppServerMode             string
	AppServerListen           string
	AppServerSocket           string
	ControlAPIListen          string
	UIStaticDir               string
	UIDevOrigin               string
	YMessengerEnabled         bool
	YMessengerRobotLogin      string
	YMessengerOAuthTeamToken  string
	YMessengerAllowedSenders  []string
	YMessengerPollInterval    time.Duration
	YMessengerRequireApproval bool
	ReleaseProcessesJSON      string
	ArcanumReviewEnabled      bool
	ArcanumReviewLogin        string
	ArcanumYABin              string
	ArcanumReviewPollInterval time.Duration
	ArcanumReviewCWD          string
	ArcanumAutoStartAuthors   []string
	ExternalRequestsTopicID   int64
	ExternalRequestDefaultCWD string
	ExternalApprovalPolicy    string
	ExternalApprovalsReviewer string
	ExternalSandboxMode       string
	TelegramBotToken          string
	AllowedUserIDs            []int64
	SyncGroupID               int64
	SyncInitialTopicLimit     int
	DefaultCWD                string
	CodexChatsRoot            string
	LogEnabled                bool
	DiagnosticLogs            bool
	SyncPollInterval          time.Duration
	RequestTimeout            time.Duration
	IndexRefreshInterval      time.Duration
	DeliveryRetryBase         time.Duration
	DeliveryMaxAttempts       int
	telegramConfigErr         error
}

const DefaultSyncInitialTopicLimit = 5

var telegramTokenPattern = regexp.MustCompile(`^[0-9]+:[A-Za-z0-9_-]+$`)

var runtimeEnvPassthroughKeys = []string{
	"HTTP_PROXY",
	"HTTPS_PROXY",
	"ALL_PROXY",
	"NO_PROXY",
	"http_proxy",
	"https_proxy",
	"all_proxy",
	"no_proxy",
	"NODE_USE_ENV_PROXY",
}

func RuntimeEnvPassthroughKeys() []string {
	return append([]string(nil), runtimeEnvPassthroughKeys...)
}

func Load() (Config, error) {
	values, err := LoadEnvFile(ConfigFilePath())
	if err != nil {
		return Config{}, err
	}
	applyRuntimeEnv(values)
	return fromSource(envSource{lookup: os.LookupEnv, file: values}), nil
}

// FromSetupValues validates values selected for the new file, using environment
// values as defaults. The installed service reads the file in its own environment.
func FromSetupValues(values map[string]string) Config {
	return fromSource(envSource{file: values, lookup: func(key string) (string, bool) {
		if strings.TrimSpace(values[key]) != "" {
			return "", false
		}
		return os.LookupEnv(key)
	}})
}

func applyRuntimeEnv(values map[string]string) {
	for _, key := range runtimeEnvPassthroughKeys {
		value := strings.TrimSpace(values[key])
		if value == "" {
			continue
		}
		if existing, ok := os.LookupEnv(key); ok && strings.TrimSpace(existing) != "" {
			continue
		}
		_ = os.Setenv(key, value)
	}
}

func FromEnv() Config {
	cfg, err := Load()
	if err == nil {
		return cfg
	}
	return fromSource(envSource{lookup: os.LookupEnv})
}

func fromSource(source envSource) Config {
	paths := defaultPaths(source.get("CTR_GO_HOME"))
	cwd, err := os.Getwd()
	if err != nil {
		cwd = "."
	}
	defaultCWD := source.path("CTR_GO_DEFAULT_CWD", cwd)
	codexBin := source.get("CTR_GO_CODEX_BIN")
	if codexBin == "" {
		codexBin = "codex"
	}
	listen := source.get("CTR_GO_APP_SERVER_LISTEN")
	if listen == "" {
		listen = "stdio://"
	}
	appServerMode := strings.ToLower(strings.TrimSpace(source.get("CTR_GO_APP_SERVER_MODE")))
	if appServerMode == "" {
		appServerMode = "spawned"
	}
	externalRequestDefaultCWD := source.path("CTR_GO_EXTERNAL_REQUEST_DEFAULT_CWD", defaultCWD)
	arcanumYABin := source.get("CTR_GO_ARCANUM_YA_BIN")
	if arcanumYABin == "" {
		arcanumYABin = "ya"
	}
	return Config{
		Paths:                     paths,
		CodexBin:                  codexBin,
		AppServerMode:             appServerMode,
		AppServerListen:           listen,
		AppServerSocket:           source.get("CTR_GO_APP_SERVER_SOCKET"),
		ControlAPIListen:          source.get("CTR_GO_CONTROL_API_LISTEN"),
		UIStaticDir:               source.path("CTR_GO_UI_STATIC_DIR", ""),
		UIDevOrigin:               source.get("CTR_GO_UI_DEV_ORIGIN"),
		YMessengerEnabled:         source.bool("CTR_GO_YMESSENGER_ENABLED", false),
		YMessengerRobotLogin:      source.get("CTR_GO_YMESSENGER_ROBOT_LOGIN"),
		YMessengerOAuthTeamToken:  source.get("CTR_GO_YMESSENGER_OAUTH_TEAM_TOKEN"),
		YMessengerAllowedSenders:  parseStringList(source.get("CTR_GO_YMESSENGER_ALLOWED_SENDERS")),
		YMessengerPollInterval:    source.durationSeconds("CTR_GO_YMESSENGER_POLL_SECONDS", 2*time.Second),
		YMessengerRequireApproval: source.bool("CTR_GO_YMESSENGER_REQUIRE_APPROVAL", true),
		ReleaseProcessesJSON:      source.get("CTR_GO_RELEASE_PROCESSES"),
		ArcanumReviewEnabled:      source.bool("CTR_GO_ARCANUM_REVIEW_ENABLED", false),
		ArcanumReviewLogin:        source.get("CTR_GO_ARCANUM_REVIEW_LOGIN"),
		ArcanumYABin:              arcanumYABin,
		ArcanumReviewPollInterval: source.durationSeconds("CTR_GO_ARCANUM_REVIEW_POLL_SECONDS", time.Minute),
		ArcanumReviewCWD:          source.path("CTR_GO_ARCANUM_REVIEW_CWD", externalRequestDefaultCWD),
		ArcanumAutoStartAuthors:   parseStringList(source.get("CTR_GO_ARCANUM_REVIEW_AUTO_START_AUTHORS")),
		ExternalRequestsTopicID:   parseInt64(source.get("CTR_GO_EXTERNAL_REQUESTS_TOPIC_ID")),
		ExternalRequestDefaultCWD: externalRequestDefaultCWD,
		ExternalApprovalPolicy:    strings.TrimSpace(source.get("CTR_GO_EXTERNAL_REQUEST_APPROVAL_POLICY")),
		ExternalApprovalsReviewer: strings.TrimSpace(source.get("CTR_GO_EXTERNAL_REQUEST_APPROVALS_REVIEWER")),
		ExternalSandboxMode:       strings.TrimSpace(source.get("CTR_GO_EXTERNAL_REQUEST_SANDBOX_MODE")),
		TelegramBotToken:          source.first("CTR_GO_TELEGRAM_BOT_TOKEN", "CTR_TELEGRAM_BOT_TOKEN"),
		AllowedUserIDs:            parseInt64List(source.first("CTR_GO_ALLOWED_USER_IDS", "CTR_ALLOWED_USER_IDS")),
		SyncGroupID:               parseInt64(source.get("CTR_GO_SYNC_GROUP_ID")),
		SyncInitialTopicLimit:     source.positiveInt("CTR_GO_SYNC_INITIAL_TOPIC_LIMIT", DefaultSyncInitialTopicLimit),
		DefaultCWD:                defaultCWD,
		BoardChatCWD:              source.path("CTR_GO_BOARD_CHAT_CWD", defaultCWD),
		BoardChatModel:            source.get("CTR_GO_BOARD_CHAT_MODEL"),
		BoardChatName:             source.get("CTR_GO_BOARD_CHAT_NAME"),
		BoardFixName:              source.get("CTR_GO_BOARD_FIX_NAME"),
		CodexChatsRoot:            source.path("CTR_GO_CODEX_CHATS_ROOT", DefaultCodexChatsRoot()),
		LogEnabled:                source.bool("CTR_GO_LOG_ENABLED", true),
		DiagnosticLogs:            source.bool("CTR_GO_DIAGNOSTIC_LOGS", true),
		SyncPollInterval:          source.durationSeconds("CTR_GO_SYNC_POLL_SECONDS", 60*time.Second),
		RequestTimeout:            source.durationSeconds("CTR_GO_REQUEST_TIMEOUT_SECONDS", 30*time.Second),
		IndexRefreshInterval:      source.durationSeconds("CTR_GO_INDEX_REFRESH_SECONDS", 45*time.Second),
		DeliveryRetryBase:         source.durationSeconds("CTR_GO_DELIVERY_RETRY_SECONDS", 5*time.Second),
		DeliveryMaxAttempts:       source.int("CTR_GO_DELIVERY_MAX_ATTEMPTS", 5),
		telegramConfigErr:         validateTelegramValues(source),
	}
}

func (c Config) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		Home                      string  `json:"home"`
		DBPath                    string  `json:"db_path"`
		CodexBin                  string  `json:"codex_bin"`
		AppServerMode             string  `json:"app_server_mode"`
		AppServerListen           string  `json:"app_server_listen"`
		AppServerSocket           string  `json:"app_server_socket,omitempty"`
		ControlAPIListen          string  `json:"control_api_listen,omitempty"`
		YMessengerEnabled         bool    `json:"ymessenger_enabled"`
		YMessengerConfigured      bool    `json:"ymessenger_configured"`
		YMessengerPollSeconds     float64 `json:"ymessenger_poll_seconds"`
		YMessengerRequireApproval bool    `json:"ymessenger_require_approval"`
		ArcanumReviewEnabled      bool    `json:"arcanum_review_enabled"`
		ArcanumReviewConfigured   bool    `json:"arcanum_review_configured"`
		ArcanumReviewLogin        string  `json:"arcanum_review_login,omitempty"`
		ArcanumReviewPollSeconds  float64 `json:"arcanum_review_poll_seconds"`
		ArcanumReviewCWD          string  `json:"arcanum_review_cwd,omitempty"`
		ExternalRequestsTopicID   int64   `json:"external_requests_topic_id,omitempty"`
		ExternalRequestDefaultCWD string  `json:"external_request_default_cwd,omitempty"`
		ExternalApprovalPolicy    string  `json:"external_request_approval_policy,omitempty"`
		ExternalApprovalsReviewer string  `json:"external_request_approvals_reviewer,omitempty"`
		ExternalSandboxMode       string  `json:"external_request_sandbox_mode,omitempty"`
		HasTelegramToken          bool    `json:"telegram_configured"`
		AllowedUserIDs            []int64 `json:"allowed_user_ids"`
		SyncGroupID               int64   `json:"sync_group_id,omitempty"`
		SyncInitialTopicLimit     int     `json:"sync_initial_topic_limit"`
		DefaultCWD                string  `json:"default_cwd"`
		CodexChatsRoot            string  `json:"codex_chats_root"`
		LogEnabled                bool    `json:"log_enabled"`
		DiagnosticLogs            bool    `json:"diagnostic_logs"`
		SyncPollSeconds           float64 `json:"sync_poll_seconds"`
		RequestTimeoutSeconds     float64 `json:"request_timeout_seconds"`
		GoOS                      string  `json:"goos"`
		GoArch                    string  `json:"goarch"`
	}{
		Home:                      c.Paths.Home,
		DBPath:                    c.Paths.DBPath,
		CodexBin:                  c.CodexBin,
		AppServerMode:             c.AppServerMode,
		AppServerListen:           c.AppServerListen,
		AppServerSocket:           c.AppServerSocket,
		ControlAPIListen:          c.ControlAPIListen,
		YMessengerEnabled:         c.YMessengerEnabled,
		YMessengerConfigured:      strings.TrimSpace(c.YMessengerOAuthTeamToken) != "",
		YMessengerPollSeconds:     c.YMessengerPollInterval.Seconds(),
		YMessengerRequireApproval: c.YMessengerRequireApproval,
		ArcanumReviewEnabled:      c.ArcanumReviewEnabled,
		ArcanumReviewConfigured:   strings.TrimSpace(c.ArcanumReviewLogin) != "" && strings.TrimSpace(c.ArcanumYABin) != "",
		ArcanumReviewLogin:        c.ArcanumReviewLogin,
		ArcanumReviewPollSeconds:  c.ArcanumReviewPollInterval.Seconds(),
		ArcanumReviewCWD:          c.ArcanumReviewCWD,
		ExternalRequestsTopicID:   c.ExternalRequestsTopicID,
		ExternalRequestDefaultCWD: c.ExternalRequestDefaultCWD,
		ExternalApprovalPolicy:    c.ExternalApprovalPolicy,
		ExternalApprovalsReviewer: c.ExternalApprovalsReviewer,
		ExternalSandboxMode:       c.ExternalSandboxMode,
		HasTelegramToken:          c.TelegramEnabled() && c.ValidateTelegram() == nil,
		AllowedUserIDs:            c.AllowedUserIDs,
		SyncGroupID:               c.SyncGroupID,
		SyncInitialTopicLimit:     positiveOrDefault(c.SyncInitialTopicLimit, DefaultSyncInitialTopicLimit),
		DefaultCWD:                c.DefaultCWD,
		CodexChatsRoot:            c.CodexChatsRoot,
		LogEnabled:                c.LogEnabled,
		DiagnosticLogs:            c.DiagnosticLogs,
		SyncPollSeconds:           c.SyncPollInterval.Seconds(),
		RequestTimeoutSeconds:     c.RequestTimeout.Seconds(),
		GoOS:                      runtime.GOOS,
		GoArch:                    runtime.GOARCH,
	})
}

func (c Config) TelegramEnabled() bool {
	return c.SyncGroupID != 0
}

func validateTelegramValues(source envSource) error {
	token := source.first("CTR_GO_TELEGRAM_BOT_TOKEN", "CTR_TELEGRAM_BOT_TOKEN")
	user := source.first("CTR_GO_ALLOWED_USER_IDS", "CTR_ALLOWED_USER_IDS")
	group := source.get("CTR_GO_SYNC_GROUP_ID")
	topic := source.get("CTR_GO_EXTERNAL_REQUESTS_TOPIC_ID")
	limit := source.get("CTR_GO_SYNC_INITIAL_TOPIC_LIMIT")
	if token == "" && user == "" && group == "" && topic == "" && limit == "" {
		return nil
	}
	var invalid []string
	botID, _, _ := strings.Cut(token, ":")
	botNumber, botErr := strconv.ParseInt(botID, 10, 64)
	if !telegramTokenPattern.MatchString(token) || botErr != nil || botNumber <= 0 {
		invalid = append(invalid, "CTR_GO_TELEGRAM_BOT_TOKEN")
	}
	if id, err := strconv.ParseInt(user, 10, 64); err != nil || id <= 0 {
		invalid = append(invalid, "CTR_GO_ALLOWED_USER_IDS")
	}
	if id, err := strconv.ParseInt(group, 10, 64); err != nil || id >= 0 {
		invalid = append(invalid, "CTR_GO_SYNC_GROUP_ID")
	}
	if topic != "" {
		if id, err := strconv.ParseInt(topic, 10, 64); err != nil || id <= 0 {
			invalid = append(invalid, "CTR_GO_EXTERNAL_REQUESTS_TOPIC_ID")
		}
	}
	if limit != "" {
		if count, err := strconv.Atoi(limit); err != nil || count <= 0 {
			invalid = append(invalid, "CTR_GO_SYNC_INITIAL_TOPIC_LIMIT")
		}
	}
	if len(invalid) != 0 {
		return fmt.Errorf("incomplete or invalid Telegram configuration (%s): set the bot token, one user ID and the Sync group ID, or remove all Telegram settings", strings.Join(invalid, ", "))
	}
	return nil
}

func (c Config) ValidateTelegram() error {
	if c.telegramConfigErr != nil {
		return c.telegramConfigErr
	}
	if c.TelegramBotToken == "" && len(c.AllowedUserIDs) == 0 && !c.TelegramEnabled() && c.ExternalRequestsTopicID == 0 {
		return nil
	}
	if strings.TrimSpace(c.TelegramBotToken) == "" {
		return fmt.Errorf("CTR_GO_TELEGRAM_BOT_TOKEN is required for Telegram")
	}
	return c.ValidateTelegramSurface()
}

func (c Config) ValidateTelegramSurface() error {
	if c.SyncGroupID >= 0 {
		return fmt.Errorf("CTR_GO_SYNC_GROUP_ID must be a negative Telegram supergroup id")
	}
	if len(c.AllowedUserIDs) != 1 {
		return fmt.Errorf("CTR_GO_ALLOWED_USER_IDS must contain exactly one Telegram user id")
	}
	if c.AllowedUserIDs[0] <= 0 {
		return fmt.Errorf("CTR_GO_ALLOWED_USER_IDS must contain one positive Telegram user id")
	}
	return nil
}

func (c Config) ValidateYMessenger() error {
	if !c.YMessengerEnabled {
		return nil
	}
	if !c.TelegramEnabled() && c.YMessengerRequireApproval {
		return fmt.Errorf("Yandex Messenger requires Telegram for manual approval. Disable CTR_GO_YMESSENGER_ENABLED for standalone board use or configure Telegram")
	}
	required := []struct {
		name  string
		value string
	}{
		{"CTR_GO_YMESSENGER_ROBOT_LOGIN", c.YMessengerRobotLogin},
		{"CTR_GO_YMESSENGER_OAUTH_TEAM_TOKEN", c.YMessengerOAuthTeamToken},
		{"CTR_GO_EXTERNAL_REQUEST_DEFAULT_CWD", c.ExternalRequestDefaultCWD},
	}
	for _, field := range required {
		if strings.TrimSpace(field.value) == "" {
			return fmt.Errorf("%s is required when YMessenger is enabled", field.name)
		}
	}
	if len(c.YMessengerAllowedSenders) == 0 {
		return fmt.Errorf("CTR_GO_YMESSENGER_ALLOWED_SENDERS is required when YMessenger is enabled")
	}
	if c.YMessengerPollInterval <= 0 {
		return fmt.Errorf("CTR_GO_YMESSENGER_POLL_SECONDS must be positive")
	}
	if c.TelegramEnabled() && c.ExternalRequestsTopicID == 0 {
		return fmt.Errorf("CTR_GO_EXTERNAL_REQUESTS_TOPIC_ID is required when YMessenger is enabled")
	}
	return c.validateExternalRequestPermissions()
}

func (c Config) validateExternalRequestPermissions() error {
	if !oneOf(c.ExternalApprovalPolicy, "", "never", "on-request", "untrusted") {
		return fmt.Errorf("CTR_GO_EXTERNAL_REQUEST_APPROVAL_POLICY must be never, on-request, or untrusted")
	}
	if !oneOf(c.ExternalApprovalsReviewer, "", "user", "auto_review") {
		return fmt.Errorf("CTR_GO_EXTERNAL_REQUEST_APPROVALS_REVIEWER must be user or auto_review")
	}
	if !oneOf(c.ExternalSandboxMode, "", "read-only", "workspace-write", "danger-full-access") {
		return fmt.Errorf("CTR_GO_EXTERNAL_REQUEST_SANDBOX_MODE must be read-only, workspace-write, or danger-full-access")
	}
	return nil
}

func (c Config) ValidateArcanumReview() error {
	if !c.ArcanumReviewEnabled {
		return nil
	}
	required := []struct {
		name  string
		value string
	}{
		{"CTR_GO_ARCANUM_REVIEW_LOGIN", c.ArcanumReviewLogin},
		{"CTR_GO_ARCANUM_YA_BIN", c.ArcanumYABin},
		{"CTR_GO_ARCANUM_REVIEW_CWD", c.ArcanumReviewCWD},
	}
	for _, field := range required {
		if strings.TrimSpace(field.value) == "" {
			return fmt.Errorf("%s is required when Arcanum review polling is enabled", field.name)
		}
	}
	if c.ArcanumReviewPollInterval <= 0 {
		return fmt.Errorf("CTR_GO_ARCANUM_REVIEW_POLL_SECONDS must be positive")
	}
	if c.TelegramEnabled() && c.ExternalRequestsTopicID == 0 {
		return fmt.Errorf("CTR_GO_EXTERNAL_REQUESTS_TOPIC_ID is required when Arcanum review polling is enabled")
	}
	if !filepath.IsAbs(c.ArcanumReviewCWD) {
		return fmt.Errorf("CTR_GO_ARCANUM_REVIEW_CWD must be an absolute path")
	}
	return c.validateExternalRequestPermissions()
}

func oneOf(value string, allowed ...string) bool {
	value = strings.ToLower(strings.TrimSpace(value))
	for _, candidate := range allowed {
		if value == candidate {
			return true
		}
	}
	return false
}

func DefaultCodexChatsRoot() string {
	userHome, _ := os.UserHomeDir()
	if strings.TrimSpace(userHome) == "" {
		return filepath.Join("Documents", "Codex")
	}
	return filepath.Join(userHome, "Documents", "Codex")
}

func ConfigFilePath() string {
	if value := strings.TrimSpace(os.Getenv("CTR_GO_CONFIG")); value != "" {
		return filepath.Clean(value)
	}
	return filepath.Join(DefaultPaths().Home, "config.env")
}

func LoadEnvFile(path string) (map[string]string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	return ParseEnvFile(data, path)
}

func ParseEnvFile(data []byte, name string) (map[string]string, error) {
	values := make(map[string]string)
	lines := strings.Split(string(data), "\n")
	for i, rawLine := range lines {
		line := strings.TrimSpace(strings.TrimSuffix(rawLine, "\r"))
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		if !ok {
			return nil, fmt.Errorf("%s:%d: expected KEY=VALUE", name, i+1)
		}
		key = strings.TrimSpace(key)
		if !validEnvKey(key) {
			return nil, fmt.Errorf("%s:%d: invalid key %q", name, i+1, key)
		}
		parsed, err := parseEnvFileValue(value)
		if err != nil {
			return nil, fmt.Errorf("%s:%d: %w", name, i+1, err)
		}
		values[key] = parsed
	}
	return values, nil
}

func parseEnvFileValue(raw string) (string, error) {
	value := strings.TrimSpace(raw)
	if len(value) >= 2 && value[0] == '"' && value[len(value)-1] == '"' {
		return strconv.Unquote(value)
	}
	if len(value) >= 2 && value[0] == '\'' && value[len(value)-1] == '\'' {
		return value[1 : len(value)-1], nil
	}
	return value, nil
}

func validEnvKey(key string) bool {
	if key == "" {
		return false
	}
	first := key[0]
	if !(first == '_' || first >= 'A' && first <= 'Z' || first >= 'a' && first <= 'z') {
		return false
	}
	for i := 1; i < len(key); i++ {
		ch := key[i]
		if !(ch == '_' || ch >= 'A' && ch <= 'Z' || ch >= 'a' && ch <= 'z' || ch >= '0' && ch <= '9') {
			return false
		}
	}
	return true
}

func positiveOrDefault(value, fallback int) int {
	if value <= 0 {
		return fallback
	}
	return value
}

type envSource struct {
	lookup func(string) (string, bool)
	file   map[string]string
}

func (s envSource) get(key string) string {
	if s.lookup != nil {
		if value, ok := s.lookup(key); ok && strings.TrimSpace(value) != "" {
			return strings.TrimSpace(value)
		}
	}
	if s.file != nil {
		if value, ok := s.file[key]; ok && strings.TrimSpace(value) != "" {
			return strings.TrimSpace(value)
		}
	}
	return ""
}

func (s envSource) first(keys ...string) string {
	for _, key := range keys {
		if value := s.get(key); value != "" {
			return value
		}
	}
	return ""
}

func (s envSource) string(key, fallback string) string {
	value := s.get(key)
	if value == "" {
		return fallback
	}
	return value
}

func (s envSource) path(key, fallback string) string {
	value := s.string(key, fallback)
	if strings.TrimSpace(value) == "" {
		return ""
	}
	return filepath.Clean(value)
}

func (s envSource) int(key string, fallback int) int {
	value := s.get(key)
	if value == "" {
		return fallback
	}
	parsed, err := strconv.Atoi(value)
	if err != nil {
		return fallback
	}
	return parsed
}

func (s envSource) positiveInt(key string, fallback int) int {
	return positiveOrDefault(s.int(key, fallback), fallback)
}

func (s envSource) bool(key string, fallback bool) bool {
	value := strings.TrimSpace(strings.ToLower(s.get(key)))
	if value == "" {
		return fallback
	}
	switch value {
	case "1", "true", "t", "yes", "y", "on", "enabled":
		return true
	case "0", "false", "f", "no", "n", "off", "disabled":
		return false
	default:
		return fallback
	}
}

func (s envSource) durationSeconds(key string, fallback time.Duration) time.Duration {
	value := s.get(key)
	if value == "" {
		return fallback
	}
	parsed, err := strconv.ParseFloat(value, 64)
	if err != nil {
		return fallback
	}
	return time.Duration(parsed * float64(time.Second))
}

func parseInt64List(raw string) []int64 {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	parts := strings.FieldsFunc(raw, func(r rune) bool {
		return r == ',' || r == ';' || r == ' ' || r == '\n' || r == '\t'
	})
	out := make([]int64, 0, len(parts))
	for _, part := range parts {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		value, err := strconv.ParseInt(part, 10, 64)
		if err != nil {
			continue
		}
		out = append(out, value)
	}
	return out
}

func parseStringList(raw string) []string {
	parts := strings.FieldsFunc(raw, func(r rune) bool {
		return r == ',' || r == ';' || r == ' ' || r == '\n' || r == '\t'
	})
	seen := make(map[string]struct{}, len(parts))
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		value := strings.ToLower(strings.TrimSpace(part))
		if value == "" {
			continue
		}
		if _, ok := seen[value]; ok {
			continue
		}
		seen[value] = struct{}{}
		out = append(out, value)
	}
	return out
}

func parseInt64(raw string) int64 {
	value, _ := strconv.ParseInt(strings.TrimSpace(raw), 10, 64)
	return value
}
