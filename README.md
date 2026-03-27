# YashanDB Exporter

[![Build Status](https://github.com/yashan-technologies/yashandb_exporter/actions/workflows/build.yml/badge.svg)](https://github.com/yashan-technologies/yashandb_exporter)
[![GoDoc](https://godoc.org/github.com/yashan-technologies/yashandb_exporter?status.svg)](http://godoc.org/github.com/yashan-technologies/yashandb_exporter)

A [Prometheus](https://prometheus.io/) exporter for [YashanDB](https://www.yashandb.com/), modeled after the Oracle/MySQL exporters.

YashanDB is a relational database with Oracle compatibility. This exporter provides comprehensive metrics collection for monitoring YashanDB instances.

## Description

The YashanDB Exporter exposes the following metrics:

### Exporter Metrics
- `yashandb_exporter_last_scrape_duration_seconds` - Duration of the last scrape
- `yashandb_exporter_last_scrape_error` - Whether the last scrape resulted in an error
- `yashandb_exporter_scrapes_total` - Total number of scrapes
- `yashandb_exporter_scrape_errors_total` - Total number of scrape errors

### Database Metrics
- `yashandb_up` - Whether the YashanDB server is up
- `yashandb_sessions_value` - Gauge metric with count of sessions by status and type
- `yashandb_resource_current_utilization` - Generic counter from v$resource_limit
- `yashandb_resource_limit_value` - Resource limit values
- `yashandb_activity_value` - Activity metrics (parse count, execute count, commits, rollbacks)
- `yashandb_process_count` - Process count
- `yashandb_wait_time_value` - Wait time metrics by class
- `yashandb_tablespace_bytes` - Tablespace bytes used
- `yashandb_tablespace_max_bytes` - Tablespace max bytes
- `yashandb_tablespace_free` - Tablespace free bytes
- `yashandb_tablespace_used_percent` - Tablespace usage percentage
- `yashandb_database_value` - Database information
- `yashandb_instance_value` - Instance information
- `yashandb_memory_value` - Memory/SGA statistics

## Installation

### Docker / Podman

```bash
# Pull the image
docker pull yashan-technologies/yashandb_exporter:latest

# Run the exporter
docker run -d \
  -p 9162:9162 \
  -e DATA_SOURCE_NAME="sys/password@yashandb-host:1688" \
  yashan-technologies/yashandb_exporter:latest
```

### Binary Release

Download the latest release from the [releases page](https://github.com/yashan-technologies/yashandb_exporter/releases).

### Build from Source

```bash
# Clone the repository
git clone https://github.com/yashan-technologies/yashandb_exporter.git
cd yashandb_exporter

# Build
make go-build

# Or build for specific platform
make go-build-linux-amd64
```

## Prerequisites

### YashanDB C Driver (libyascli)

The YashanDB Go driver requires the C driver to be installed:

```bash
# Download and install C driver from YashanDB official site
# For detailed instructions, see YashanDB documentation

# Verify installation
ls ~/.yashandb/client/lib/libyascli.so
```

For more information, refer to the [YashanDB Go driver documentation](https://github.com/yashan-technologies/yashandb-go).

## Usage

### Environment Variables

Set the `DATA_SOURCE_NAME` environment variable before starting:

```bash
export DATA_SOURCE_NAME="sys/password@yashandb-host:1688"
./yashandb_exporter --web.listen-address 0.0.0.0:9162
```

### DSN Format

The DSN format for YashanDB is:

```
user/password@host:port
```

Examples:

```bash
# Basic connection
export DATA_SOURCE_NAME="sys/password@localhost:1688"

# Remote server
export DATA_SOURCE_NAME="monitor_user/secret@192.168.1.100:1688"
```

### Command Line Flags

```bash
Usage of yashandb_exporter:
  --log.format value
        If set use a syslog logger or JSON logging
  --log.level value
        Only log messages with the given severity or above
  --custom.metrics string
        File that may contain various custom metrics in toml or yaml format
  --default.metrics string
        Default metrics file in toml or yaml format
  --web.listen-address string
        Address to listen on for web interface and telemetry (default ":9162")
  --web.telemetry-path string
        Path under which to expose metrics (default "/metrics")
  --database.maxIdleConns int
        Number of maximum idle connections in the connection pool
  --database.maxOpenConns int
        Number of maximum open connections in the connection pool (default 10)
  --database.dsn string
        Connection string to a data source
  --database.dsnFile string
        File to read connection string from
  --query.timeout int
        Query timeout in seconds (default 5)
  --scrape.interval duration
        Interval between each scrape (default 0s)
```

### Default Metrics Configuration

The exporter comes with a default set of metrics in `default-metrics.toml`. You can modify this file or provide a different one using the `--default.metrics` option.

### Custom Metrics Configuration

You can define custom metrics using TOML or YAML format:

**TOML Example:**
```toml
[[metric]]
context = "slow_queries"
labels = [ "sql_id" ]
metricsdesc = { elapsed_time = "Elapsed time in seconds", executions = "Number of executions" }
request = '''
SELECT sql_id, elapsed_time, executions 
FROM v$sql 
WHERE elapsed_time > 1000000 
ORDER BY elapsed_time DESC
'''
```

**YAML Example:**
```yaml
metrics:
- context: "table_sizes"
  labels: ["owner", "table_name"]
  metricsdesc:
    size_bytes: "Table size in bytes"
    row_count: "Approximate row count"
  request: |
    SELECT owner, table_name, bytes as size_bytes, num_rows as row_count
    FROM dba_segments s
    JOIN dba_tables t ON s.owner = t.owner AND s.segment_name = t.table_name
    WHERE s.segment_type = 'TABLE'
```

Specify custom metrics using:

```bash
./yashandb_exporter --custom.metrics /path/to/custom-metrics.toml
```

## Web UI

The exporter includes a Web UI for managing SQL configuration and viewing SQL fingerprints.

Access the Web UI at: `http://localhost:9162/ui/`

Features:
- Edit TOML configuration files directly in the browser
- View and search SQL fingerprints
- Automatic configuration backup on save

## Default Metrics Requirements

Ensure the monitoring user has appropriate privileges:

```sql
-- Grant necessary privileges
GRANT SELECT ON v$session TO monitor_user;
GRANT SELECT ON v$process TO monitor_user;
GRANT SELECT ON v$sysstat TO monitor_user;
GRANT SELECT ON v$resource_limit TO monitor_user;
GRANT SELECT ON v$waitclassmetric TO monitor_user;
GRANT SELECT ON v$system_wait_class TO monitor_user;
GRANT SELECT ON dba_tablespace_usage_metrics TO monitor_user;
GRANT SELECT ON dba_tablespaces TO monitor_user;
GRANT SELECT ON v$database TO monitor_user;
GRANT SELECT ON v$instance TO monitor_user;
GRANT SELECT ON v$sgainfo TO monitor_user;
GRANT SELECT ON v$transaction TO monitor_user;
GRANT SELECT ON v$lock TO monitor_user;
```

## Integration with SystemD

Create a systemd service file `/etc/systemd/system/yashandb_exporter.service`:

```ini
[Unit]
Description=YashanDB Prometheus Exporter
After=network.target

[Service]
Type=simple
User=yashandb_exporter
Environment="DATA_SOURCE_NAME=sys/password@localhost:1688"
ExecStart=/usr/local/bin/yashandb_exporter \
  --default.metrics "/etc/yashandb_exporter/default-metrics.toml" \
  --log.level error \
  --web.listen-address 0.0.0.0:9162
Restart=always

[Install]
WantedBy=multi-user.target
```

Enable and start the service:

```bash
sudo systemctl daemon-reload
sudo systemctl enable yashandb_exporter
sudo systemctl start yashandb_exporter
```

## Integration with Grafana

You can create dashboards using the exported metrics. Example queries:

```promql
# Tablespace usage percentage
yashandb_tablespace_used_percent

# Active sessions
sum(yashandb_sessions_value)

# Database up status
yashandb_up

# Parse count rate
rate(yashandb_activity_value{name="parse_count_total"}[5m])
```

## SQL Fingerprint Collection

The exporter supports SQL fingerprinting for query analysis. Enable by adding to your custom metrics:

```toml
[[metric]]
context = "sql_fingerprint"
metricsdesc = { 
    executions = "Number of executions",
    elapsed_time = "Total elapsed time",
    cpu_time = "Total CPU time"
}
labels = [ "sql_text" ]
sql_fingerprint = true
request = '''
SELECT sql_text, executions, elapsed_time, cpu_time
FROM v$sql
WHERE executions > 0
'''
```

## Troubleshooting

### Connection Issues

If you see "unable to connect to DB" errors:

1. Verify YashanDB C driver is installed:
   ```bash
   ls ~/.yashandb/client/lib/libyascli.so
   ```

2. Check connection string format:
   ```bash
   export DATA_SOURCE_NAME="user/password@host:port"
   ```

3. Verify network connectivity to YashanDB server

### Query Timeout

Increase the query timeout if you have complex queries:

```bash
./yashandb_exporter --query.timeout 10
```

### Debug Logging

Enable debug logging for detailed output:

```bash
./yashandb_exporter --log.level debug
```

## Contributing

Contributions are welcome! Please feel free to submit a Pull Request.

## License

Apache License 2.0

## Acknowledgements

This project is inspired by the [Oracle DB Exporter](https://github.com/iamseth/oracledb_exporter) and adapted for YashanDB.
