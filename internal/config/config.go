package config

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

type Config struct {
	AppEnv string
	HTTP   HTTPConfig
	DB     DBConfig
	Auth   AuthConfig
	Trust  TrustConfig
	Votes  VoteConfig
	WS     WSConfig
}

type HTTPConfig struct {
	Addr              string
	ReadHeaderTimeout time.Duration
	ReadTimeout       time.Duration
	WriteTimeout      time.Duration
	IdleTimeout       time.Duration
	MaxHeaderBytes    int
	MaxBodyBytes      int64
	TrustedProxies    []string
	CORSAllowedOrigins []string
	ShutdownTimeout   time.Duration
}

type DBConfig struct {
	URL            string
	MaxConns       int32
	MinConns       int32
	MaxConnIdle    time.Duration
	MaxConnLife    time.Duration
	RetentionDays  int
}

type AuthConfig struct {
	JWTSigningKey      string
	JWTIssuer          string
	AccessTokenTTL     time.Duration
	RefreshTokenTTL    time.Duration
	IPHashSecret       string
	RequireAttestation bool
	RootURL            string // public API origin used in emailed links
	SMTP               SMTPConfig
}

type SMTPConfig struct {
	Host     string
	Port     int
	Username string
	Password string
	From     string
}

type TrustConfig struct {
	MaxRouteDistanceM    float64
	MaxAccuracyM         float64
	MaxSpeedKMH          float64
	ShadowQuorum         int
	ShadowRadiusM        float64
	ConsensusWindow      time.Duration
	MaxDevicesPerIP      int
	MaxReportingPerBusIP int
	OutlierDistanceM     float64
}

type VoteConfig struct {
	ApprovalTrustedVoters int
}

type WSConfig struct {
	OriginPatterns   []string
	ReadLimitBytes   int64
	PingInterval     time.Duration
	PongTimeout      time.Duration
	WriteTimeout     time.Duration
	TicketTTL        time.Duration
	MaxConnsPerIP    int
	MaxConnsPerDev   int
	MaxSubsPerConn   int
	SendBufferSize   int
}

// Load reads environment variables, applies environment-aware defaults, and fails fast if invalid.
func Load() (Config, error) {
	appEnv := getEnv("APP_ENV", "development")
	defaultAttest := appEnv == "production"

	cfg := Config{
		AppEnv: appEnv,
		HTTP: HTTPConfig{
			Addr:               getEnv("HTTP_ADDR", ":8080"),
			ReadHeaderTimeout:  getDuration("HTTP_READ_HEADER_TIMEOUT", 5*time.Second),
			ReadTimeout:        getDuration("HTTP_READ_TIMEOUT", 15*time.Second),
			WriteTimeout:       getDuration("HTTP_WRITE_TIMEOUT", 15*time.Second),
			IdleTimeout:        getDuration("HTTP_IDLE_TIMEOUT", 60*time.Second),
			MaxHeaderBytes:     getInt("HTTP_MAX_HEADER_BYTES", 1<<16),
			MaxBodyBytes:       getInt64("HTTP_MAX_BODY_BYTES", 256<<10),
			TrustedProxies:     splitCSV(os.Getenv("TRUSTED_PROXIES")),
			CORSAllowedOrigins: splitCSV(os.Getenv("CORS_ALLOWED_ORIGINS")),
			ShutdownTimeout:    getDuration("SHUTDOWN_TIMEOUT", 15*time.Second),
		},
		DB: DBConfig{
			URL:           os.Getenv("DATABASE_URL"),
			MaxConns:      int32(getInt("DB_MAX_CONNS", 25)),
			MinConns:      int32(getInt("DB_MIN_CONNS", 5)),
			MaxConnIdle:   getDuration("DB_MAX_CONN_IDLE", 5*time.Minute),
			MaxConnLife:   getDuration("DB_MAX_CONN_LIFE", 30*time.Minute),
			RetentionDays: getInt("LOCATION_RETENTION_DAYS", 7),
		},
		Auth: AuthConfig{
			JWTSigningKey:      os.Getenv("JWT_SIGNING_KEY"),
			JWTIssuer:          getEnv("JWT_ISSUER", "bus-tracker-api"),
			AccessTokenTTL:     getDuration("ACCESS_TOKEN_TTL", 15*time.Minute),
			RefreshTokenTTL:    getDuration("REFRESH_TOKEN_TTL", 30*24*time.Hour),
			IPHashSecret:       os.Getenv("IP_HASH_SECRET"),
			RequireAttestation: getBool("REQUIRE_ATTESTATION", defaultAttest),
			RootURL:            strings.TrimRight(getEnv("AUTH_ROOT_URL", "http://localhost:8080"), "/"),
			SMTP: SMTPConfig{
				Host:     getEnv("SMTP_HOST", ""),
				Port:     getInt("SMTP_PORT", 587),
				Username: getEnv("SMTP_USERNAME", ""),
				Password: os.Getenv("SMTP_PASSWORD"),
				From:     getEnv("SMTP_FROM", "no-reply@example.com"),
			},
		},
		Trust: TrustConfig{
			MaxRouteDistanceM:    getFloat("LOCATION_MAX_ROUTE_DIST_M", 50.0),
			MaxAccuracyM:         getFloat("LOCATION_MAX_ACCURACY_M", 50.0),
			MaxSpeedKMH:          getFloat("LOCATION_MAX_SPEED_KMH", 120.0),
			ShadowQuorum:         getInt("LOCATION_SHADOW_QUORUM", 3),
			ShadowRadiusM:        getFloat("LOCATION_SHADOW_RADIUS_M", 100.0),
			ConsensusWindow:      getDuration("LOCATION_CONSENSUS_WINDOW", 30*time.Second),
			MaxDevicesPerIP:      getInt("SYBIL_MAX_DEVICES_PER_IP", 2),
			MaxReportingPerBusIP: getInt("SYBIL_MAX_REPORTING_PER_BUS_IP", 3),
			OutlierDistanceM:     getFloat("LOCATION_OUTLIER_DISTANCE_M", 150.0),
		},
		Votes: VoteConfig{
			ApprovalTrustedVoters: getInt("APPROVAL_TRUSTED_VOTERS", 5),
		},
		WS: WSConfig{
			OriginPatterns: splitCSV(os.Getenv("WS_ORIGIN_PATTERNS")),
			ReadLimitBytes: getInt64("WS_READ_LIMIT_BYTES", 4096),
			PingInterval:   getDuration("WS_PING_INTERVAL", 30*time.Second),
			PongTimeout:    getDuration("WS_PONG_TIMEOUT", 10*time.Second),
			WriteTimeout:   getDuration("WS_WRITE_TIMEOUT", 5*time.Second),
			TicketTTL:      getDuration("WS_TICKET_TTL", 30*time.Second),
			MaxConnsPerIP:  getInt("WS_MAX_CONNS_PER_IP", 10),
			MaxConnsPerDev: getInt("WS_MAX_CONNS_PER_DEVICE", 3),
			MaxSubsPerConn: getInt("WS_MAX_SUBS_PER_CONN", 20),
			SendBufferSize: getInt("WS_SEND_BUFFER_SIZE", 64),
		},
	}

	if err := cfg.Validate(); err != nil {
		return Config{}, fmt.Errorf("invalid configuration: %w", err)
	}
	return cfg, nil
}

func (c Config) IsProduction() bool {
	return c.AppEnv == "production"
}

func (c Config) Validate() error {
	var errs []error

	switch c.AppEnv {
	case "development", "staging", "production":
	default:
		errs = append(errs, fmt.Errorf("APP_ENV must be development, staging, or production"))
	}

	if _, _, err := net.SplitHostPort(c.HTTP.Addr); err != nil {
		errs = append(errs, fmt.Errorf("HTTP_ADDR invalid: %w", err))
	}
	if c.DB.URL == "" {
		errs = append(errs, errors.New("DATABASE_URL is required"))
	} else if _, err := url.Parse(c.DB.URL); err != nil {
		errs = append(errs, fmt.Errorf("DATABASE_URL invalid: %w", err))
	}
	if len(c.Auth.JWTSigningKey) < 32 {
		errs = append(errs, errors.New("JWT_SIGNING_KEY must be at least 32 characters"))
	}
	if len(c.Auth.IPHashSecret) < 32 {
		errs = append(errs, errors.New("IP_HASH_SECRET must be at least 32 characters"))
	}
	if c.Auth.AccessTokenTTL <= 0 || c.Auth.AccessTokenTTL > time.Hour {
		errs = append(errs, errors.New("ACCESS_TOKEN_TTL must be between 1s and 1h"))
	}
	if smtp := c.Auth.SMTP; smtp.Host != "" {
		if smtp.Username == "" || smtp.Password == "" {
			errs = append(errs, errors.New("SMTP_USERNAME and SMTP_PASSWORD are required with SMTP_HOST"))
		}
		if smtp.Port < 1 || smtp.Port > 65535 {
			errs = append(errs, errors.New("SMTP_PORT must be between 1 and 65535"))
		}
	}
	if c.IsProduction() {
		// Without SMTP the development mailer would write codes to the log.
		if c.Auth.SMTP.Host == "" {
			errs = append(errs, errors.New("SMTP_HOST is required in production"))
		}
		if !strings.HasPrefix(c.Auth.RootURL, "https://") {
			errs = append(errs, errors.New("AUTH_ROOT_URL must be https in production"))
		}
	}
	if c.DB.RetentionDays < 1 {
		errs = append(errs, errors.New("LOCATION_RETENTION_DAYS must be >= 1"))
	}
	if c.Trust.MaxRouteDistanceM <= 0 || c.Trust.MaxAccuracyM <= 0 || c.Trust.MaxSpeedKMH <= 0 {
		errs = append(errs, errors.New("location thresholds must be positive"))
	}
	if c.Trust.ShadowQuorum < 1 || c.Trust.MaxDevicesPerIP < 1 {
		errs = append(errs, errors.New("shadow quorum and Sybil IP caps must be >= 1"))
	}
	if c.Votes.ApprovalTrustedVoters < 1 {
		errs = append(errs, errors.New("APPROVAL_TRUSTED_VOTERS must be >= 1"))
	}
	for _, cidr := range c.HTTP.TrustedProxies {
		if strings.Contains(cidr, "/") {
			if _, _, err := net.ParseCIDR(cidr); err != nil {
				errs = append(errs, fmt.Errorf("invalid TRUSTED_PROXIES CIDR %q: %w", cidr, err))
			}
		} else if net.ParseIP(cidr) == nil {
			errs = append(errs, fmt.Errorf("invalid TRUSTED_PROXIES IP %q", cidr))
		}
	}
	if c.IsProduction() && len(c.WS.OriginPatterns) == 0 {
		errs = append(errs, errors.New("WS_ORIGIN_PATTERNS is required in production"))
	}
	return errors.Join(errs...)
}

func getEnv(k, def string) string {
	if v := strings.TrimSpace(os.Getenv(k)); v != "" {
		return v
	}
	return def
}

func getInt(k string, def int) int {
	v := strings.TrimSpace(os.Getenv(k))
	if v == "" {
		return def
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return def
	}
	return n
}

func getInt64(k string, def int64) int64 {
	v := strings.TrimSpace(os.Getenv(k))
	if v == "" {
		return def
	}
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil {
		return def
	}
	return n
}

func getFloat(k string, def float64) float64 {
	v := strings.TrimSpace(os.Getenv(k))
	if v == "" {
		return def
	}
	f, err := strconv.ParseFloat(v, 64)
	if err != nil {
		return def
	}
	return f
}

func getBool(k string, def bool) bool {
	v := strings.TrimSpace(os.Getenv(k))
	if v == "" {
		return def
	}
	b, err := strconv.ParseBool(v)
	if err != nil {
		return def
	}
	return b
}

func getDuration(k string, def time.Duration) time.Duration {
	v := strings.TrimSpace(os.Getenv(k))
	if v == "" {
		return def
	}
	d, err := time.ParseDuration(v)
	if err != nil {
		return def
	}
	return d
}

func splitCSV(raw string) []string {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if trimmed := strings.TrimSpace(p); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}