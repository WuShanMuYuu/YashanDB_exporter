package collector

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"hash"
	"io"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/BurntSushi/toml"
	"github.com/go-kit/log"
	"github.com/go-kit/log/level"
	"github.com/prometheus/client_golang/prometheus"
	"sigs.k8s.io/yaml"


)

// Exporter collects YashanDB metrics. It implements prometheus.Collector.
type Exporter struct {
	config           *Config
	mu               *sync.Mutex
	metricsToScrape  Metrics
	scrapeInterval   *time.Duration
	dsn              string
	duration, error  prometheus.Gauge
	totalScrapes     prometheus.Counter
	scrapeErrors     *prometheus.CounterVec
	scrapeResults    []prometheus.Metric
	up               prometheus.Gauge
	db               *sql.DB
	logger           log.Logger
	sqlNormalizer    *SQLNormalizer
	fingerprintStore *SQLFingerprintStore
}

// Config is the configuration of the exporter
type Config struct {
	DSN                string
	MaxIdleConns       int
	MaxOpenConns       int
	CustomMetrics      string
	QueryTimeout       int
	DefaultMetricsFile string
}

// CreateDefaultConfig returns the default configuration of the Exporter
func CreateDefaultConfig() *Config {
	return &Config{
		MaxIdleConns:       0,
		MaxOpenConns:       10,
		CustomMetrics:      "",
		QueryTimeout:       5,
		DefaultMetricsFile: "",
	}
}

// Metric is an object description
type Metric struct {
	Context          string
	Labels           []string
	MetricsDesc      map[string]string
	MetricsType      map[string]string
	MetricsBuckets   map[string]map[string]string
	FieldToAppend    string
	Request          string
	IgnoreZeroResult bool
	SQLFingerprint   bool // Mark as SQL fingerprint collection
}

// Metrics is a container structure for prometheus metrics
type Metrics struct {
	Metric []Metric `json:"metrics"`
}

var (
	additionalMetrics Metrics
	hashMap           = make(map[int][]byte)
	namespace         = "yashandb"
	exporterName      = "exporter"
)

func maskDsn(dsn string) string {
	// DSN format: user/password@host:port
	// Mask the password part
	if idx := strings.Index(dsn, "/"); idx != -1 {
		if atIdx := strings.Index(dsn, "@"); atIdx != -1 {
			return dsn[:idx+1] + "***" + dsn[atIdx:]
		}
	}
	return dsn
}

// NewExporter creates a new Exporter instance
func NewExporter(logger log.Logger, cfg *Config) (*Exporter, error) {
	e := &Exporter{
		mu:  &sync.Mutex{},
		dsn: cfg.DSN,
		duration: prometheus.NewGauge(prometheus.GaugeOpts{
			Namespace: namespace,
			Subsystem: exporterName,
			Name:      "last_scrape_duration_seconds",
			Help:      "Duration of the last scrape of metrics from YashanDB.",
		}),
		totalScrapes: prometheus.NewCounter(prometheus.CounterOpts{
			Namespace: namespace,
			Subsystem: exporterName,
			Name:      "scrapes_total",
			Help:      "Total number of times YashanDB was scraped for metrics.",
		}),
		scrapeErrors: prometheus.NewCounterVec(prometheus.CounterOpts{
			Namespace: namespace,
			Subsystem: exporterName,
			Name:      "scrape_errors_total",
			Help:      "Total number of times an error occurred scraping a YashanDB database.",
		}, []string{"collector"}),
		error: prometheus.NewGauge(prometheus.GaugeOpts{
			Namespace: namespace,
			Subsystem: exporterName,
			Name:      "last_scrape_error",
			Help:      "Whether the last scrape of metrics from YashanDB resulted in an error (1 for error, 0 for success).",
		}),
		up: prometheus.NewGauge(prometheus.GaugeOpts{
			Namespace: namespace,
			Name:      "up",
			Help:      "Whether the YashanDB database server is up.",
		}),
		logger:           logger,
		config:           cfg,
		sqlNormalizer:    NewSQLNormalizer(),
		fingerprintStore: NewSQLFingerprintStore(),
	}
	e.metricsToScrape = e.DefaultMetrics()
	err := e.connect()
	return e, err
}

// Describe describes all the metrics exported by the YashanDB exporter.
func (e *Exporter) Describe(ch chan<- *prometheus.Desc) {
	metricCh := make(chan prometheus.Metric)
	doneCh := make(chan struct{})

	go func() {
		for m := range metricCh {
			ch <- m.Desc()
		}
		close(doneCh)
	}()

	e.Collect(metricCh)
	close(metricCh)
	<-doneCh
}

// Collect implements prometheus.Collector.
func (e *Exporter) Collect(ch chan<- prometheus.Metric) {
	// If running scheduled scrapes, only return cached results
	if e.scrapeInterval != nil && *e.scrapeInterval != 0 {
		e.mu.Lock()
		for _, r := range e.scrapeResults {
			ch <- r
		}
		e.mu.Unlock()
		return
	}

	// Otherwise do a normal scrape per request
	e.mu.Lock()
	defer e.mu.Unlock()
	e.scrape(ch)
	ch <- e.duration
	ch <- e.totalScrapes
	ch <- e.error
	e.scrapeErrors.Collect(ch)
	ch <- e.up
}

// RunScheduledScrapes runs scrapes on a timer rather than per Collect call
func (e *Exporter) RunScheduledScrapes(ctx context.Context, si time.Duration) {
	e.scrapeInterval = &si
	ticker := time.NewTicker(si)
	defer ticker.Stop()

	for {
		select {
		case <-ticker.C:
			e.mu.Lock()
			e.scheduledScrape()
			e.mu.Unlock()
		case <-ctx.Done():
			return
		}
	}
}

func (e *Exporter) scheduledScrape() {
	metricCh := make(chan prometheus.Metric, 5)

	wg := &sync.WaitGroup{}
	wg.Add(1)
	go func() {
		defer wg.Done()
		e.scrapeResults = []prometheus.Metric{}
		for {
			scrapeResult, more := <-metricCh
			if more {
				e.scrapeResults = append(e.scrapeResults, scrapeResult)
				continue
			}
			return
		}
	}()
	e.scrape(metricCh)

	// Report metadata metrics
	metricCh <- e.duration
	metricCh <- e.totalScrapes
	metricCh <- e.error
	e.scrapeErrors.Collect(metricCh)
	metricCh <- e.up

	close(metricCh)
	wg.Wait()
}

func (e *Exporter) scrape(ch chan<- prometheus.Metric) {
	e.totalScrapes.Inc()
	var err error
	var errmutex sync.Mutex

	defer func(begun time.Time) {
		e.duration.Set(time.Since(begun).Seconds())
		if err == nil {
			e.error.Set(0)
		} else {
			e.error.Set(1)
		}
	}(time.Now())

	if err = e.db.Ping(); err != nil {
		if strings.Contains(err.Error(), "sql: database is closed") {
			level.Info(e.logger).Log("msg", "Reconnecting to DB")
			err = e.connect()
			if err != nil {
				level.Error(e.logger).Log("msg", "error reconnecting to DB", "error", err.Error())
			}
		}
	}

	if err = e.db.Ping(); err != nil {
		level.Error(e.logger).Log("msg", "error pinging yashandb", "error", err.Error())
		e.up.Set(0)
		return
	}

	level.Debug(e.logger).Log("msg", "Successfully pinged YashanDB database", "dsn", maskDsn(e.dsn))
	e.up.Set(1)

	if e.checkIfMetricsChanged() {
		e.reloadMetrics()
	}

	wg := sync.WaitGroup{}

	for _, metric := range e.metricsToScrape.Metric {
		wg.Add(1)
		metric := metric // https://golang.org/doc/faq#closures_and_goroutines

		f := func() {
			defer wg.Done()

			level.Debug(e.logger).Log("msg", "About to scrape metric")
			level.Debug(e.logger).Log("Metric MetricsDesc", fmt.Sprintf("%+v", metric.MetricsDesc))
			level.Debug(e.logger).Log("Metric Context", metric.Context)
			level.Debug(e.logger).Log("Metric MetricsType", fmt.Sprintf("%+v", metric.MetricsType))
			level.Debug(e.logger).Log("Metric Labels", fmt.Sprintf("%+v", metric.Labels))
			level.Debug(e.logger).Log("Metric FieldToAppend", metric.FieldToAppend)
			level.Debug(e.logger).Log("Metric IgnoreZeroResult", fmt.Sprintf("%+v", metric.IgnoreZeroResult))
			level.Debug(e.logger).Log("Metric Request", metric.Request)

			if len(metric.Request) == 0 {
				level.Error(e.logger).Log("msg", "Error scraping for metric", "desc", metric.MetricsDesc, "error", "Did you forget to define request in your metrics config file?")
				return
			}

			if len(metric.MetricsDesc) == 0 {
				level.Error(e.logger).Log("msg", "Error scraping for query", "request", metric.Request, "error", "Did you forget to define metricsdesc in your metrics config file?")
				return
			}

			for column, metricType := range metric.MetricsType {
				if metricType == "histogram" {
					_, ok := metric.MetricsBuckets[column]
					if !ok {
						level.Error(e.logger).Log("msg", "Unable to find MetricsBuckets configuration key for metric", "metric", column)
						return
					}
				}
			}

			scrapeStart := time.Now()
			if err1 := e.ScrapeMetric(e.db, ch, metric); err1 != nil {
				errmutex.Lock()
				{
					err = err1
				}
				errmutex.Unlock()
				level.Error(e.logger).Log("scrapeMetricContext", metric.Context, "ScrapeDuration", time.Since(scrapeStart), "error", err1.Error())
				e.scrapeErrors.WithLabelValues(metric.Context).Inc()
			} else {
				level.Debug(e.logger).Log("msg", "successfully scraped metric", "context", metric.Context, "desc", metric.MetricsDesc, "duration", time.Since(scrapeStart))
			}
		}
		go f()
	}
	wg.Wait()
}

func (e *Exporter) connect() error {
	level.Debug(e.logger).Log("msg", "launching connection", "dsn", maskDsn(e.dsn))
	// YashanDB driver name is "yasdb"
	db, err := sql.Open("yasdb", e.dsn)
	if err != nil {
		level.Error(e.logger).Log("msg", "error while connecting to database", "error", err)
		return err
	}
	level.Debug(e.logger).Log("msg", "set max idle connections", "value", e.config.MaxIdleConns)
	db.SetMaxIdleConns(e.config.MaxIdleConns)
	level.Debug(e.logger).Log("msg", "set max open connections", "value", e.config.MaxOpenConns)
	db.SetMaxOpenConns(e.config.MaxOpenConns)
	level.Debug(e.logger).Log("msg", "successfully connected to database", "dsn", maskDsn(e.dsn))
	e.db = db
	return nil
}

func (e *Exporter) checkIfMetricsChanged() bool {
	for i, _customMetrics := range strings.Split(e.config.CustomMetrics, ",") {
		if len(_customMetrics) == 0 {
			continue
		}
		level.Debug(e.logger).Log("msg", "checking modifications in metrics definition file", "file", _customMetrics)
		h := sha256.New()
		if err := hashFile(h, _customMetrics); err != nil {
			level.Error(e.logger).Log("msg", "unable to get file hash", "error", err.Error())
			return false
		}
		// If any of files has been changed reload metrics
		if !bytes.Equal(hashMap[i], h.Sum(nil)) {
			level.Info(e.logger).Log("msg", "metrics file has been changed, reloading", "file", _customMetrics)
			hashMap[i] = h.Sum(nil)
			return true
		}
	}
	return false
}

func hashFile(h hash.Hash, fn string) error {
	f, err := os.Open(fn)
	if err != nil {
		return err
	}
	defer f.Close()
	if _, err := io.Copy(h, f); err != nil {
		return err
	}
	return nil
}

func (e *Exporter) reloadMetrics() {
	// Truncate metricsToScrape
	e.metricsToScrape.Metric = []Metric{}

	// Load default metrics
	defaultMetrics := e.DefaultMetrics()
	e.metricsToScrape.Metric = defaultMetrics.Metric

	// If custom metrics, load it
	if strings.Compare(e.config.CustomMetrics, "") != 0 {
		for _, _customMetrics := range strings.Split(e.config.CustomMetrics, ",") {
			if strings.HasSuffix(_customMetrics, "toml") {
				if err := loadTomlMetricsConfig(_customMetrics, &additionalMetrics); err != nil {
					panic(err)
				}
			} else {
				if err := loadYamlMetricsConfig(_customMetrics, &additionalMetrics); err != nil {
					panic(err)
				}
			}
			level.Info(e.logger).Log("msg", "Successfully loaded custom metrics", "file", _customMetrics)
			level.Debug(e.logger).Log("msg", "custom metrics parsed content", "content", fmt.Sprintf("%+v", additionalMetrics))
			e.metricsToScrape.Metric = append(e.metricsToScrape.Metric, additionalMetrics.Metric...)
		}
	} else {
		level.Debug(e.logger).Log("msg", "No custom metrics defined")
	}
}

func loadYamlMetricsConfig(_metricsFileName string, metrics *Metrics) error {
	yamlBytes, err := os.ReadFile(_metricsFileName)
	if err != nil {
		return fmt.Errorf("cannot read the metrics config %s: %w", _metricsFileName, err)
	}
	if err := yaml.Unmarshal(yamlBytes, metrics); err != nil {
		return fmt.Errorf("cannot unmarshal the metrics config %s: %w", _metricsFileName, err)
	}
	return nil
}

func loadTomlMetricsConfig(_customMetrics string, metrics *Metrics) error {
	if _, err := toml.DecodeFile(_customMetrics, metrics); err != nil {
		return fmt.Errorf("cannot read the metrics config %s: %w", _customMetrics, err)
	}
	return nil
}

// ScrapeMetric is an interface method to call scrapeGenericValues using Metric struct values
func (e *Exporter) ScrapeMetric(db *sql.DB, ch chan<- prometheus.Metric, metricDefinition Metric) error {
	level.Debug(e.logger).Log("msg", "calling function ScrapeGenericValues()")

	// If SQL fingerprint collection, use specialized processing logic
	if metricDefinition.SQLFingerprint {
		return e.scrapeSQLFingerprint(db, ch, metricDefinition)
	}

	return e.scrapeGenericValues(db, ch, metricDefinition.Context, metricDefinition.Labels,
		metricDefinition.MetricsDesc, metricDefinition.MetricsType, metricDefinition.MetricsBuckets,
		metricDefinition.FieldToAppend, metricDefinition.IgnoreZeroResult,
		metricDefinition.Request)
}

// Generic method for retrieving metrics.
func (e *Exporter) scrapeGenericValues(db *sql.DB, ch chan<- prometheus.Metric, context string, labels []string,
	metricsDesc map[string]string, metricsType map[string]string, metricsBuckets map[string]map[string]string, fieldToAppend string, ignoreZeroResult bool, request string) error {
	metricsCount := 0
	genericParser := func(row map[string]string) error {
		// Construct labels value
		labelsValues := []string{}
		for _, label := range labels {
			labelsValues = append(labelsValues, row[label])
		}
		// Construct Prometheus values to send back
		for metric, metricHelp := range metricsDesc {
			value, err := strconv.ParseFloat(strings.TrimSpace(row[metric]), 64)
			// If not a float, skip current metric
			if err != nil {
				level.Error(e.logger).Log("msg", "Unable to convert current value to float", "metric", metric, "metricHelp", metricHelp, "value", row[metric])
				continue
			}
			level.Debug(e.logger).Log("msg", "Query result", "value", value)
			// If metric does not use a field content in metric's name
			if strings.Compare(fieldToAppend, "") == 0 {
				desc := prometheus.NewDesc(
					prometheus.BuildFQName(namespace, context, metric),
					metricHelp,
					labels, nil,
				)
				if metricsType[strings.ToLower(metric)] == "histogram" {
					count, err := strconv.ParseUint(strings.TrimSpace(row["count"]), 10, 64)
					if err != nil {
						level.Error(e.logger).Log("msg", "Unable to convert count value to int", "metric", metric, "metricHelp", metricHelp, "value", row["count"])
						continue
					}
					buckets := make(map[float64]uint64)
					for field, le := range metricsBuckets[metric] {
						lelimit, err := strconv.ParseFloat(strings.TrimSpace(le), 64)
						if err != nil {
							level.Error(e.logger).Log("msg", "Unable to convert bucket limit value to float", "metric", metric, "metricHelp", metricHelp, "bucketlimit", le)
							continue
						}
						counter, err := strconv.ParseUint(strings.TrimSpace(row[field]), 10, 64)
						if err != nil {
							level.Error(e.logger).Log("msg", "Unable to convert field value to int", "field", field, "metric", metric, "metricHelp", metricHelp, "value", row[field])
							continue
						}
						buckets[lelimit] = counter
					}
					ch <- prometheus.MustNewConstHistogram(desc, count, value, buckets, labelsValues...)
				} else {
					ch <- prometheus.MustNewConstMetric(desc, getMetricType(metric, metricsType), value, labelsValues...)
				}
				// If no labels, use metric name
			} else {
				desc := prometheus.NewDesc(
					prometheus.BuildFQName(namespace, context, cleanName(row[fieldToAppend])),
					metricHelp,
					nil, nil,
				)
				if metricsType[strings.ToLower(metric)] == "histogram" {
					count, err := strconv.ParseUint(strings.TrimSpace(row["count"]), 10, 64)
					if err != nil {
						level.Error(e.logger).Log("msg", "Unable to convert count value to int", "metric", metric, "metricHelp", metricHelp, "value", row["count"])
						continue
					}
					buckets := make(map[float64]uint64)
					for field, le := range metricsBuckets[metric] {
						lelimit, err := strconv.ParseFloat(strings.TrimSpace(le), 64)
						if err != nil {
							level.Error(e.logger).Log("msg", "Unable to convert bucket limit value to float", "metric", metric, "metricHelp", metricHelp, "bucketlimit", le)
							continue
						}
						counter, err := strconv.ParseUint(strings.TrimSpace(row[field]), 10, 64)
						if err != nil {
							level.Error(e.logger).Log("msg", "Unable to convert field value to int", "field", field, "metric", metric, "metricHelp", metricHelp, "value", row[field])
							continue
						}
						buckets[lelimit] = counter
					}
					ch <- prometheus.MustNewConstHistogram(desc, count, value, buckets)
				} else {
					ch <- prometheus.MustNewConstMetric(desc, getMetricType(metric, metricsType), value)
				}
			}
			metricsCount++
		}
		return nil
	}
	level.Debug(e.logger).Log("msg", "Calling function GeneratePrometheusMetrics()")
	err := e.generatePrometheusMetrics(db, genericParser, request)
	level.Debug(e.logger).Log("msg", "ScrapeGenericValues() completed", "metricsCount", metricsCount)
	if err != nil {
		return err
	}
	if !ignoreZeroResult && metricsCount == 0 {
		return errors.New("no metrics found while parsing")
	}
	return err
}

// Inspired by https://kylewbanks.com/blog/query-result-to-map-in-golang
// Parse SQL result and call parsing function to each row
func (e *Exporter) generatePrometheusMetrics(db *sql.DB, parse func(row map[string]string) error, query string) error {
	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(e.config.QueryTimeout)*time.Second)
	defer cancel()
	rows, err := db.QueryContext(ctx, query)

	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return errors.New("yashandb query timed out")
	}

	if err != nil {
		return err
	}
	cols, err := rows.Columns()
	defer rows.Close()

	for rows.Next() {
		// Create a slice of interface{}'s to represent each column,
		// and a second slice to contain pointers to each item in the columns slice.
		columns := make([]interface{}, len(cols))
		columnPointers := make([]interface{}, len(cols))
		for i := range columns {
			columnPointers[i] = &columns[i]
		}

		// Scan the result into the column pointers...
		if err := rows.Scan(columnPointers...); err != nil {
			return err
		}

		// Create our map, and retrieve the value for each column from the pointers slice,
		// storing it in the map with the name of the column as the key.
		m := make(map[string]string)
		for i, colName := range cols {
			val := columnPointers[i].(*interface{})
			m[strings.ToLower(colName)] = fmt.Sprintf("%v", *val)
		}
		// Call function to parse row
		if err := parse(m); err != nil {
			return err
		}
	}
	return nil
}

func getMetricType(metricType string, metricsType map[string]string) prometheus.ValueType {
	var strToPromType = map[string]prometheus.ValueType{
		"gauge":     prometheus.GaugeValue,
		"counter":   prometheus.CounterValue,
		"histogram": prometheus.UntypedValue,
	}

	strType, ok := metricsType[strings.ToLower(metricType)]
	if !ok {
		return prometheus.GaugeValue
	}
	valueType, ok := strToPromType[strings.ToLower(strType)]
	if !ok {
		panic(errors.New("error while getting prometheus type " + strings.ToLower(strType)))
	}
	return valueType
}

func cleanName(s string) string {
	s = strings.ReplaceAll(s, " ", "_") // Remove spaces
	s = strings.ReplaceAll(s, "-", "_") // Remove hyphens
	s = strings.ReplaceAll(s, "(", "")  // Remove open parenthesis
	s = strings.ReplaceAll(s, ")", "")  // Remove close parenthesis
	s = strings.ReplaceAll(s, "/", "")  // Remove forward slashes
	s = strings.ReplaceAll(s, "*", "")  // Remove asterisks
	s = strings.ToLower(s)
	return s
}

// scrapeSQLFingerprint processes SQL fingerprint collection
// Query result must contain sql_text column and other numeric metric columns
func (e *Exporter) scrapeSQLFingerprint(db *sql.DB, ch chan<- prometheus.Metric, metricDefinition Metric) error {
	metricsCount := 0

	sqlFingerprintParser := func(row map[string]string) error {
		// Get original SQL text
		sqlText, ok := row["sql_text"]
		if !ok {
			level.Error(e.logger).Log("msg", "sql_text column not found in query result")
			return errors.New("sql_text column not found")
		}

		// Normalize SQL and calculate fingerprint
		normalizedSQL, fingerprintID := e.sqlNormalizer.NormalizeAndFingerprint(sqlText)

		// Store fingerprint mapping
		e.fingerprintStore.Set(fingerprintID, normalizedSQL)

		level.Debug(e.logger).Log("msg", "SQL fingerprint calculated", "fingerprint_id", fingerprintID, "normalized_sql", normalizedSQL)

		// 1. Generate sql_info metric (value always 1)
		infoDesc := prometheus.NewDesc(
			prometheus.BuildFQName(namespace, "sql", "info"),
			"SQL metadata with fingerprint and normalized SQL text",
			[]string{"fingerprint_id", "normalized_sql"}, nil,
		)
		ch <- prometheus.MustNewConstMetric(infoDesc, prometheus.GaugeValue, 1, fingerprintID, normalizedSQL)

		// 2. Generate numeric metrics (only using fingerprint_id as label)
		for metric, metricHelp := range metricDefinition.MetricsDesc {
			if metric == "sql_text" {
				continue // Skip sql_text field
			}

			valueStr, ok := row[metric]
			if !ok {
				continue
			}

			value, err := strconv.ParseFloat(strings.TrimSpace(valueStr), 64)
			if err != nil {
				level.Error(e.logger).Log("msg", "Unable to convert value to float", "metric", metric, "value", valueStr)
				continue
			}

			desc := prometheus.NewDesc(
				prometheus.BuildFQName(namespace, "sql", metric),
				metricHelp,
				[]string{"fingerprint_id"}, nil,
			)

			metricType := getMetricType(metric, metricDefinition.MetricsType)
			ch <- prometheus.MustNewConstMetric(desc, metricType, value, fingerprintID)
			metricsCount++
		}

		return nil
	}

	level.Debug(e.logger).Log("msg", "Scraping SQL fingerprint metrics")
	err := e.generatePrometheusMetrics(db, sqlFingerprintParser, metricDefinition.Request)
	level.Debug(e.logger).Log("msg", "SQL fingerprint scrape completed", "metricsCount", metricsCount)

	if err != nil {
		return err
	}

	if !metricDefinition.IgnoreZeroResult && metricsCount == 0 {
		return errors.New("no metrics found while parsing SQL fingerprint")
	}

	return nil
}

// GetFingerprintStore returns the fingerprint store (for Web UI use)
func (e *Exporter) GetFingerprintStore() *SQLFingerprintStore {
	return e.fingerprintStore
}
