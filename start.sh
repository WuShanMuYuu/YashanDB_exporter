#!/bin/bash
# Start script for YashanDB Exporter

set -e

# Configuration
EXPORTER_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
PID_FILE="/var/run/yashandb_exporter.pid"
LOG_FILE="/var/log/yashandb_exporter.log"

# Default configuration
export DATA_SOURCE_NAME="${DATA_SOURCE_NAME:-yashan/yashan123@10.168.1.206:1688}"
export DEFAULT_METRICS="${DEFAULT_METRICS:-${EXPORTER_DIR}/default-metrics.toml}"
export PORT="${PORT:-9162}"

# Build command arguments
ARGS=""
ARGS="${ARGS} --default.metrics ${DEFAULT_METRICS}"
ARGS="${ARGS} --web.listen-address 0.0.0.0:${PORT}"

if [ -n "${CUSTOM_METRICS}" ]; then
    ARGS="${ARGS} --custom.metrics ${CUSTOM_METRICS}"
fi

if [ -n "${QUERY_TIMEOUT}" ]; then
    ARGS="${ARGS} --query.timeout ${QUERY_TIMEOUT}"
fi

if [ -n "${LOG_LEVEL}" ]; then
    ARGS="${ARGS} --log.level ${LOG_LEVEL}"
fi

# Check if already running
if [ -f "${PID_FILE}" ]; then
    PID=$(cat "${PID_FILE}")
    if ps -p "${PID}" > /dev/null 2>&1; then
        echo "YashanDB Exporter is already running (PID: ${PID})"
        exit 1
    else
        rm -f "${PID_FILE}"
    fi
fi

# Check if exporter binary exists
if [ ! -f "${EXPORTER_DIR}/yashandb_exporter" ]; then
    echo "Error: yashandb_exporter binary not found in ${EXPORTER_DIR}"
    echo "Please build the exporter first: make go-build"
    exit 1
fi

# Start the exporter
echo "Starting YashanDB Exporter..."
echo "  DSN: ${DATA_SOURCE_NAME}"
echo "  Default Metrics: ${DEFAULT_METRICS}"
if [ -n "${CUSTOM_METRICS}" ]; then
    echo "  Custom Metrics: ${CUSTOM_METRICS}"
fi

nohup "${EXPORTER_DIR}/yashandb_exporter" ${ARGS} >> "${LOG_FILE}" 2>&1 &
PID=$!
echo ${PID} > "${PID_FILE}"

sleep 2

# Check if process started successfully
if ps -p "${PID}" > /dev/null 2>&1; then
    echo "YashanDB Exporter started successfully (PID: ${PID})"
    echo "  Metrics: http://localhost:${PORT}/metrics"
    echo "  Web UI:  http://localhost:${PORT}/ui/"
    echo "  Log:     ${LOG_FILE}"
else
    echo "Failed to start YashanDB Exporter. Check log: ${LOG_FILE}"
    rm -f "${PID_FILE}"
    exit 1
fi
