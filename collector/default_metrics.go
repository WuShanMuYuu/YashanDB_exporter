package collector

import (
	"errors"
	"strings"

	"github.com/BurntSushi/toml"
	"github.com/go-kit/log/level"
)

// Default metrics for YashanDB - using YashanDB system views
// YashanDB is compatible with Oracle syntax and has similar system views
const defaultMetricsConst = `
[[metric]]
context = "sessions"
labels = [ "status", "type" ]
metricsdesc = { value= "Gauge metric with count of sessions by status and type." }
request = "SELECT status, type, COUNT(*) as value FROM v$session GROUP BY status, type"

[[metric]]
context = "resource"
labels = [ "resource_name" ]
metricsdesc = { current_utilization= "Generic counter metric from v$resource_limit view in YashanDB (current value).", limit_value="Generic counter metric from v$resource_limit view in YashanDB (UNLIMITED: -1)." }
request="SELECT resource_name,current_utilization,CASE WHEN TRIM(limit_value) LIKE 'UNLIMITED' THEN '-1' ELSE TRIM(limit_value) END as limit_value FROM v$resource_limit"

[[metric]]
context = "activity"
metricsdesc = { value="Generic counter metric from v$sysstat view in YashanDB." }
fieldtoappend = "name"
request = "SELECT name, value FROM v$sysstat WHERE name IN ('parse count (total)', 'execute count', 'user commits', 'user rollbacks')"

[[metric]]
context = "process"
metricsdesc = { count="Gauge metric with count of processes." }
request = "SELECT COUNT(*) as count FROM v$process"

[[metric]]
context = "wait_time"
metricsdesc = { value="Generic counter metric from v$waitclassmetric view in YashanDB." }
fieldtoappend= "wait_class"
request = '''
SELECT
  n.wait_class as WAIT_CLASS,
  round(m.time_waited/m.INTSIZE_CSEC,3) as VALUE
FROM
  v$waitclassmetric  m, v$system_wait_class n
WHERE
  m.wait_class_id=n.wait_class_id AND n.wait_class != 'Idle'
'''

[[metric]]
context = "tablespace"
labels = [ "tablespace", "type" ]
metricsdesc = { bytes = "Generic counter metric of tablespaces bytes in YashanDB.", max_bytes = "Generic counter metric of tablespaces max bytes in YashanDB.", free = "Generic counter metric of tablespaces free bytes in YashanDB.", used_percent = "Gauge metric showing as a percentage of how much of the tablespace has been used." }
request = '''
SELECT
    dt.tablespace_name as tablespace,
    dt.contents as type,
    dt.block_size * dtum.used_space as bytes,
    dt.block_size * dtum.tablespace_size as max_bytes,
    dt.block_size * (dtum.tablespace_size - dtum.used_space) as free,
    dtum.used_percent
FROM  dba_tablespace_usage_metrics dtum, dba_tablespaces dt
WHERE dtum.tablespace_name = dt.tablespace_name
ORDER by tablespace
'''

[[metric]]
context = "database"
metricsdesc = { value = "Database information metric." }
labels = [ "database_name", "platform_name", "log_mode", "open_mode" ]
request = '''
SELECT 
    name as database_name,
    platform_name,
    log_mode,
    open_mode,
    1 as value
FROM v$database
'''

[[metric]]
context = "instance"
metricsdesc = { value = "Instance information metric." }
labels = [ "instance_name", "host_name", "version", "startup_time" ]
request = '''
SELECT 
    instance_name,
    host_name,
    version,
    TO_CHAR(startup_time, 'YYYY-MM-DD HH24:MI:SS') as startup_time,
    1 as value
FROM v$instance
'''

[[metric]]
context = "memory"
metricsdesc = { value = "Memory usage statistics from v$sgainfo." }
fieldtoappend = "name"
request = '''
SELECT 
    name,
    bytes as value
FROM v$sgainfo
WHERE resizeable = 'Yes' OR name IN ('Fixed SGA Size', 'Redo Buffers')
'''
`

// DefaultMetrics loads the default metrics for YashanDB
func (e *Exporter) DefaultMetrics() Metrics {
	var metricsToScrape Metrics
	var err error
	if e.config.DefaultMetricsFile != "" {
		if strings.HasSuffix(e.config.DefaultMetricsFile, "toml") {
			err = loadTomlMetricsConfig(e.config.DefaultMetricsFile, &metricsToScrape)
		} else {
			err = loadYamlMetricsConfig(e.config.DefaultMetricsFile, &metricsToScrape)
		}
		if err == nil {
			return metricsToScrape
		}
		level.Error(e.logger).Log("msg", "Failed to load default metrics file", "file", e.config.DefaultMetricsFile, "error", err)
		level.Warn(e.logger).Log("msg", "proceeding to run with built-in default metrics")
	}

	if _, err := toml.Decode(defaultMetricsConst, &metricsToScrape); err != nil {
		level.Error(e.logger).Log("msg", err.Error())
		panic(errors.New("error while loading default metrics"))
	}
	return metricsToScrape
}
