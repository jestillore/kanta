// Package config reads the service configuration from the environment.
package config

import (
	"fmt"

	"github.com/caarlos0/env/v11"
)

// Config is every setting of the service. Values only come from the environment.
type Config struct {
	Addr string `env:"KANTA_ADDR" envDefault:":8080"`
	// Dev selects console logging and, with DevProxy, serves the Vite dev server.
	Dev      bool   `env:"KANTA_DEV" envDefault:"false"`
	DevProxy string `env:"KANTA_DEV_PROXY"`
	LogLevel string `env:"KANTA_LOG_LEVEL" envDefault:"info"`

	// MySQLDSN unset selects the in-memory store (dev only, data is lost on restart).
	MySQLDSN string `env:"KANTA_MYSQL_DSN"`
	// RedisAddr unset selects the in-memory hub: fine for one replica only.
	RedisAddr     string `env:"KANTA_REDIS_ADDR"`
	RedisPassword string `env:"KANTA_REDIS_PASSWORD"`

	// MediaDir holds the imported MIDI and lyrics files.
	MediaDir string `env:"KANTA_MEDIA_DIR" envDefault:"./data/media"`
	// SoundFont is the SF2 file the player's synthesiser uses.
	SoundFont string `env:"KANTA_SOUNDFONT" envDefault:"./data/soundfont.sf2"`

	// PublicURL is the base URL phones use to join (for the QR code). When
	// unset, the server guesses it from the request and its LAN address.
	PublicURL string `env:"KANTA_PUBLIC_URL"`
	// TrustedProxies are the proxy CIDRs whose forwarding headers are believed.
	TrustedProxies []string `env:"KANTA_TRUSTED_PROXIES" envSeparator:","`
	// AllowedOrigins are extra WebSocket origin host patterns, e.g. "karaoke.example.com".
	AllowedOrigins []string `env:"KANTA_ALLOWED_ORIGINS" envSeparator:","`

	// AdminPassword turns on the admin panel at /admin, where songs are
	// uploaded, edited and deleted. Unset, the panel is off.
	AdminPassword string `env:"KANTA_ADMIN_PASSWORD"`

	// SessionTTLHours removes sessions idle for longer than this.
	SessionTTLHours int `env:"KANTA_SESSION_TTL_HOURS" envDefault:"24"`
}

// Load parses the environment. The error names every variable that failed.
func Load() (Config, error) {
	cfg, err := env.ParseAs[Config]()
	if err != nil {
		return Config{}, fmt.Errorf("config: %w", err)
	}
	if cfg.SessionTTLHours <= 0 {
		return Config{}, fmt.Errorf("config: KANTA_SESSION_TTL_HOURS must be positive")
	}
	return cfg, nil
}
