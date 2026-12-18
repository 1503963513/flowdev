package auth

import "testing"

func TestLoadDatabasePoolConfigDefaultsAndOverrides(t *testing.T) {
	t.Setenv("DB_MAX_OPEN_CONNS", "")
	t.Setenv("DB_MAX_IDLE_CONNS", "")
	cfg, err := loadDatabasePoolConfig()
	if err != nil || cfg.MaxOpen != 40 || cfg.MaxIdle != 40 {
		t.Fatalf("defaults: cfg=%+v err=%v", cfg, err)
	}
	t.Setenv("DB_MAX_OPEN_CONNS", "24")
	cfg, err = loadDatabasePoolConfig()
	if err != nil || cfg.MaxOpen != 24 || cfg.MaxIdle != 24 {
		t.Fatalf("open override: cfg=%+v err=%v", cfg, err)
	}
	t.Setenv("DB_MAX_IDLE_CONNS", "0")
	cfg, err = loadDatabasePoolConfig()
	if err != nil || cfg.MaxOpen != 24 || cfg.MaxIdle != 0 {
		t.Fatalf("idle override: cfg=%+v err=%v", cfg, err)
	}
	t.Setenv("DB_MAX_IDLE_CONNS", "24")
	if cfg, err = loadDatabasePoolConfig(); err != nil || cfg.MaxIdle != 24 {
		t.Fatalf("maximum idle: cfg=%+v err=%v", cfg, err)
	}
}

func TestLoadDatabasePoolConfigRejectsInvalidBounds(t *testing.T) {
	cases := []struct{ open, idle string }{
		{"0", ""}, {"-1", ""}, {"1001", ""}, {"abc", ""},
		{"8", "-1"}, {"8", "9"}, {"8", "abc"},
	}
	for _, tc := range cases {
		t.Setenv("DB_MAX_OPEN_CONNS", tc.open)
		t.Setenv("DB_MAX_IDLE_CONNS", tc.idle)
		if cfg, err := loadDatabasePoolConfig(); err == nil {
			t.Errorf("accepted open=%q idle=%q as %+v", tc.open, tc.idle, cfg)
		}
	}
}
