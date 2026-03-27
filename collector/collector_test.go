package collector

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestMaskDsn(t *testing.T) {
	tests := []struct {
		name     string
		dsn      string
		expected string
	}{
		{
			name:     "standard DSN",
			dsn:      "user/password@host:1688",
			expected: "user/***@host:1688",
		},
		{
			name:     "DSN without password",
			dsn:      "user@host:1688",
			expected: "user@host:1688",
		},
		{
			name:     "empty DSN",
			dsn:      "",
			expected: "",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := maskDsn(tt.dsn)
			assert.Equal(t, tt.expected, result)
		})
	}
}

func TestCleanName(t *testing.T) {
	tests := []struct {
		name     string
		input    string
		expected string
	}{
		{
			name:     "with spaces",
			input:    "parse count (total)",
			expected: "parse_count_total",
		},
		{
			name:     "with hyphens",
			input:    "user-commits",
			expected: "user_commits",
		},
		{
			name:     "with slashes",
			input:    "system/io",
			expected: "systemio",
		},
		{
			name:     "mixed case",
			input:    "UserCommits",
			expected: "usercommits",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := cleanName(tt.input)
			assert.Equal(t, tt.expected, result)
		})
	}
}

func TestSQLNormalizer(t *testing.T) {
	normalizer := NewSQLNormalizer()

	tests := []struct {
		name              string
		input             string
		expectedNormalized string
	}{
		{
			name:              "simple select",
			input:             "SELECT * FROM users WHERE id = 123",
			expectedNormalized: "SELECT * FROM USERS WHERE ID = ?",
		},
		{
			name:              "with string literal",
			input:             "SELECT * FROM users WHERE name = 'John'",
			expectedNormalized: "SELECT * FROM USERS WHERE NAME = ?",
		},
		{
			name:              "with multiple values",
			input:             "SELECT * FROM orders WHERE amount > 100.50 AND qty = 5",
			expectedNormalized: "SELECT * FROM ORDERS WHERE AMOUNT > ? AND QTY = ?",
		},
		{
			name:              "with extra whitespace",
			input:             "SELECT   *   FROM   users",
			expectedNormalized: "SELECT * FROM USERS",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			normalized := normalizer.Normalize(tt.input)
			assert.Equal(t, tt.expectedNormalized, normalized)
			
			// Test fingerprint generation
			_, fingerprint := normalizer.NormalizeAndFingerprint(tt.input)
			assert.NotEmpty(t, fingerprint)
			assert.Equal(t, 16, len(fingerprint))
		})
	}
}

func TestSQLFingerprintStore(t *testing.T) {
	store := NewSQLFingerprintStore()

	// Test Set and Get
	store.Set("abc123", "SELECT * FROM USERS WHERE ID = ?")
	
	sql, found := store.Get("abc123")
	assert.True(t, found)
	assert.Equal(t, "SELECT * FROM USERS WHERE ID = ?", sql)
	
	// Test Get for non-existent fingerprint
	_, found = store.Get("nonexistent")
	assert.False(t, found)
	
	// Test GetAll
	store.Set("def456", "SELECT COUNT(*) FROM ORDERS")
	all := store.GetAll()
	assert.Equal(t, 2, len(all))
	assert.Equal(t, "SELECT * FROM USERS WHERE ID = ?", all["abc123"])
	assert.Equal(t, "SELECT COUNT(*) FROM ORDERS", all["def456"])
	
	// Test Clear
	store.Clear()
	all = store.GetAll()
	assert.Equal(t, 0, len(all))
}

func TestGetMetricType(t *testing.T) {
	tests := []struct {
		name        string
		metricType  string
		metricsType map[string]string
		expected    int // 1 = CounterValue, 2 = GaugeValue
	}{
		{
			name:        "default to gauge",
			metricType:  "unknown_metric",
			metricsType: map[string]string{},
			expected:    2, // GaugeValue
		},
		{
			name:       "explicit gauge",
			metricType: "my_metric",
			metricsType: map[string]string{
				"my_metric": "gauge",
			},
			expected: 2, // GaugeValue
		},
		{
			name:       "explicit counter",
			metricType: "my_metric",
			metricsType: map[string]string{
				"my_metric": "counter",
			},
			expected: 1, // CounterValue
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := getMetricType(tt.metricType, tt.metricsType)
			assert.Equal(t, tt.expected, int(result))
		})
	}
}

func TestCreateDefaultConfig(t *testing.T) {
	cfg := CreateDefaultConfig()
	assert.NotNil(t, cfg)
	assert.Equal(t, 0, cfg.MaxIdleConns)
	assert.Equal(t, 10, cfg.MaxOpenConns)
	assert.Equal(t, "", cfg.CustomMetrics)
	assert.Equal(t, 5, cfg.QueryTimeout)
	assert.Equal(t, "", cfg.DefaultMetricsFile)
}
