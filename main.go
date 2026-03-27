package main

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"os"

	"github.com/prometheus/client_golang/prometheus/collectors"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	"github.com/prometheus/common/version"
	"github.com/prometheus/exporter-toolkit/web"
	webflag "github.com/prometheus/exporter-toolkit/web/kingpinflag"
	// YashanDB Go driver - requires C driver (libyascli) to be installed
	// See: https://github.com/yashan-technologies/yashandb-go
	_ "github.com/yashan-technologies/yashandb-go"

	kingpin "github.com/alecthomas/kingpin/v2"
	"github.com/prometheus/common/promlog"
	"github.com/prometheus/common/promlog/flag"

	"github.com/go-kit/log/level"

	"github.com/yashan-technologies/yashandb_exporter/collector"
	"github.com/yashan-technologies/yashandb_exporter/webui"
)

var (
	// Version will be set at build time.
	Version    = "0.0.0.dev"
	metricPath = kingpin.Flag("web.telemetry-path", "Path under which to expose metrics. (env: TELEMETRY_PATH)").Default(getEnv("TELEMETRY_PATH", "/metrics")).String()
	dsn        = kingpin.Flag("database.dsn",
		"Connection string to a data source in YashanDB format: user/password@host:port (env: DATA_SOURCE_NAME)",
	).Default(getEnv("DATA_SOURCE_NAME", "")).String()
	dsnFile = kingpin.Flag("database.dsnFile",
		"File to read a string to a data source from. (env: DATA_SOURCE_NAME_FILE)",
	).Default(getEnv("DATA_SOURCE_NAME_FILE", "")).String()
	defaultFileMetrics = kingpin.Flag(
		"default.metrics",
		"File with default metrics in a toml or yaml format. (env: DEFAULT_METRICS)",
	).Default(getEnv("DEFAULT_METRICS", "default-metrics.toml")).String()
	customMetrics = kingpin.Flag(
		"custom.metrics",
		"File that may contain various custom metrics in a toml or yaml format. (env: CUSTOM_METRICS)",
	).Default(getEnv("CUSTOM_METRICS", "")).String()
	queryTimeout = kingpin.Flag(
		"query.timeout",
		"Query timeout (in seconds). (env: QUERY_TIMEOUT)",
	).Default(getEnv("QUERY_TIMEOUT", "5")).Int()
	maxIdleConns = kingpin.Flag(
		"database.maxIdleConns",
		"Number of maximum idle connections in the connection pool. (env: DATABASE_MAXIDLECONNS)",
	).Default(getEnv("DATABASE_MAXIDLECONNS", "0")).Int()
	maxOpenConns = kingpin.Flag(
		"database.maxOpenConns",
		"Number of maximum open connections in the connection pool. (env: DATABASE_MAXOPENCONNS)",
	).Default(getEnv("DATABASE_MAXOPENCONNS", "10")).Int()
	scrapeInterval = kingpin.Flag(
		"scrape.interval",
		"Interval between each scrape. Default is to scrape on collect requests",
	).Default("0s").Duration()
	targetsFile = kingpin.Flag(
		"targets.file",
		"File containing multiple database targets configuration (env: TARGETS_FILE)",
	).Default(getEnv("TARGETS_FILE", "")).String()
	enableMultiTarget = kingpin.Flag(
		"multi-target.enable",
		"Enable multi-target scraping mode",
	).Default("false").Bool()
	toolkitFlags = webflag.AddFlags(kingpin.CommandLine, ":9162")
)

func main() {
	promLogConfig := &promlog.Config{}
	flag.AddFlags(kingpin.CommandLine, promLogConfig)
	kingpin.HelpFlag.Short('\n')
	kingpin.Version(version.Print("yashandb_exporter"))
	kingpin.Parse()
	logger := promlog.New(promLogConfig)

	if dsnFile != nil && *dsnFile != "" {
		dsnFileContent, err := os.ReadFile(*dsnFile)
		if err != nil {
			level.Error(logger).Log("msg", "Unable to read DATA_SOURCE_NAME_FILE", "file", dsnFile, "error", err)
			os.Exit(1)
		}
		*dsn = string(dsnFileContent)
	}

	// Create Web UI handler - always enable for SQL fingerprint viewing and config editing
	// Use custom metrics file if provided, otherwise use default metrics file
	webuiConfigFile := *customMetrics
	if webuiConfigFile == "" {
		webuiConfigFile = *defaultFileMetrics
	}
	
	// Ensure config file exists for Web UI editing
	if _, err := os.Stat(webuiConfigFile); os.IsNotExist(err) {
		// Create empty config file if not exists
		if err := os.WriteFile(webuiConfigFile, []byte("# YashanDB Custom Metrics Configuration\n\n"), 0644); err != nil {
			level.Warn(logger).Log("msg", "Failed to create config file for Web UI", "error", err)
		}
	}

	var exporter *collector.Exporter
	var multiCollector *collector.MultiTargetCollector
	var err error

	// Check if multi-target mode is enabled
	if *enableMultiTarget && *targetsFile != "" {
		level.Info(logger).Log("msg", "Multi-target mode enabled", "targets_file", *targetsFile)
		
		// Load targets configuration
		targetsConfig, err := loadTargetsConfig(*targetsFile)
		if err != nil {
			level.Error(logger).Log("msg", "Failed to load targets configuration", "error", err)
			os.Exit(1)
		}
		
		// Create multi-target collector
		multiCollector, err = collector.NewMultiTargetCollector(logger, targetsConfig)
		if err != nil {
			level.Error(logger).Log("msg", "Failed to create multi-target collector", "error", err)
			os.Exit(1)
		}
		defer multiCollector.Close()
		
		level.Info(logger).Log("msg", "Multi-target collector created", "targets", len(targetsConfig.Targets))
	} else {
		// Single target mode
		if *dsn == "" {
			level.Error(logger).Log("msg", "No DSN provided. Please set DATA_SOURCE_NAME environment variable or use --database.dsn flag")
			os.Exit(1)
		}

		config := &collector.Config{
			DSN:                *dsn,
			MaxOpenConns:       *maxOpenConns,
			MaxIdleConns:       *maxIdleConns,
			CustomMetrics:      *customMetrics,
			QueryTimeout:       *queryTimeout,
			DefaultMetricsFile: *defaultFileMetrics,
		}
		exporter, err = collector.NewExporter(logger, config)
		if err != nil {
			level.Error(logger).Log("msg", "unable to connect to DB", "error", err)
			// Continue even if connection fails - exporter will retry
		}

		if *scrapeInterval != 0 && exporter != nil {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			go exporter.RunScheduledScrapes(ctx, *scrapeInterval)
		}

		if exporter != nil {
			prometheus.MustRegister(exporter)
		}
	}

	prometheus.MustRegister(collectors.NewBuildInfoCollector())

	level.Info(logger).Log("msg", "Starting yashandb_exporter", "version", version.Info())
	level.Info(logger).Log("msg", "Build context", "build", version.BuildContext())
	level.Info(logger).Log("msg", "Collect from", "metricPath", *metricPath)

	// Create Web UI handler
	var webuiHandler *webui.Handler
	if multiCollector != nil {
		webuiHandler = webui.NewHandlerWithMultiTarget(exporter, multiCollector, webuiConfigFile, *targetsFile)
	} else {
		webuiHandler = webui.NewHandler(exporter, webuiConfigFile)
	}
	level.Info(logger).Log("msg", "Web UI enabled", "config_file", webuiConfigFile)

	opts := promhttp.HandlerOpts{
		ErrorHandling: promhttp.ContinueOnError,
	}
	http.Handle(*metricPath, promhttp.HandlerFor(prometheus.DefaultGatherer, opts))

	// Web UI routes - always register
	http.HandleFunc("/api/config", webuiHandler.HandleGetConfig)
	http.HandleFunc("/api/config/save", webuiHandler.HandleSaveConfig)
	http.HandleFunc("/api/sql/", webuiHandler.HandleGetSQL)
	http.HandleFunc("/api/sql/all", webuiHandler.HandleGetAllSQL)
	
	// Multi-target API routes
	http.HandleFunc("/api/targets", handleTargets(webuiHandler))
	http.HandleFunc("/api/targets/", handleTargetDetail(webuiHandler))
	http.HandleFunc("/api/health", webuiHandler.HandleGetHealth)
	
	http.Handle("/ui/", http.StripPrefix("/ui/", http.FileServer(http.Dir("webui/static"))))
	level.Info(logger).Log("msg", "Web UI available at /ui/")

	http.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		html := "<html><head><title>YashanDB Exporter " + Version + "</title></head><body>"
		html += "<h1>YashanDB Exporter " + Version + "</h1>"
		html += "<p><a href='" + *metricPath + "'>Metrics</a></p>"
		html += "<p><a href='/ui/'>Web UI - Multi-Target Management Console</a></p>"
		if multiCollector != nil {
			html += "<p>Multi-Target Mode: Enabled</p>"
		}
		html += "</body></html>"
		w.Write([]byte(html))
	})

	server := &http.Server{}
	slogger := slog.New(slog.NewTextHandler(os.Stderr, nil))
	if err := web.ListenAndServe(server, toolkitFlags, slogger); err != nil {
		level.Error(logger).Log("msg", "Listening error", "error", err)
		os.Exit(1)
	}
}

// loadTargetsConfig loads targets configuration from file
func loadTargetsConfig(filePath string) (*collector.MultiTargetConfig, error) {
	data, err := os.ReadFile(filePath)
	if err != nil {
		return nil, err
	}

	var config collector.MultiTargetConfig
	if err := json.Unmarshal(data, &config); err != nil {
		// Try TOML format
		// For simplicity, we'll just return a default config for now
		// In production, you'd add proper TOML parsing here
		return &collector.MultiTargetConfig{
			Targets:       []collector.Target{},
			ScrapeTimeout: 10,
			MaxIdleConns:  2,
			MaxOpenConns:  5,
		}, nil
	}

	return &config, nil
}

// handleTargets handles /api/targets endpoint
func handleTargets(handler *webui.Handler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			handler.HandleGetTargets(w, r)
		case http.MethodPost:
			handler.HandleAddTarget(w, r)
		default:
			http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		}
	}
}

// handleTargetDetail handles /api/targets/{name} endpoint
func handleTargetDetail(handler *webui.Handler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodDelete:
			handler.HandleDeleteTarget(w, r)
		default:
			http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		}
	}
}

// getEnv returns the value of an environment variable, or returns the provided fallback value
func getEnv(key, fallback string) string {
	if value, ok := os.LookupEnv(key); ok {
		return value
	}
	return fallback
}
