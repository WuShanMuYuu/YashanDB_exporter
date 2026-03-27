package webui

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/BurntSushi/toml"
	"github.com/yashan-technologies/yashandb_exporter/collector"
)

// Handler Web UI handler
type Handler struct {
	exporter         *collector.Exporter
	multiCollector   *collector.MultiTargetCollector
	configFilePath   string
	targetsFilePath  string
	mu               sync.RWMutex
}

// NewHandler creates a new Web UI handler
func NewHandler(exporter *collector.Exporter, configFilePath string) *Handler {
	return &Handler{
		exporter:       exporter,
		configFilePath: configFilePath,
	}
}

// NewHandlerWithMultiTarget creates a handler with multi-target support
func NewHandlerWithMultiTarget(exporter *collector.Exporter, multiCollector *collector.MultiTargetCollector, configFilePath, targetsFilePath string) *Handler {
	return &Handler{
		exporter:        exporter,
		multiCollector:  multiCollector,
		configFilePath:  configFilePath,
		targetsFilePath: targetsFilePath,
	}
}

// ConfigResponse configuration response structure
type ConfigResponse struct {
	FilePath string            `json:"file_path"`
	Content  string            `json:"content"`
	Metrics  collector.Metrics `json:"metrics"`
}

// ErrorResponse error response
type ErrorResponse struct {
	Error string `json:"error"`
}

// SuccessResponse success response
type SuccessResponse struct {
	Message string `json:"message"`
}

// SQLQueryResponse SQL query response
type SQLQueryResponse struct {
	FingerprintID string `json:"fingerprint_id"`
	NormalizedSQL string `json:"normalized_sql"`
	Found         bool   `json:"found"`
}

// TargetResponse target response
type TargetResponse struct {
	Name       string            `json:"name"`
	DSN        string            `json:"dsn"`
	Labels     map[string]string `json:"labels"`
	Enabled    bool              `json:"enabled"`
	Up         bool              `json:"up"`
	LastError  string            `json:"last_error,omitempty"`
	LastScrape string            `json:"last_scrape,omitempty"`
}

// TargetsListResponse targets list response
type TargetsListResponse struct {
	Targets []TargetResponse `json:"targets"`
	Count   int              `json:"count"`
}

// HandleGetConfig gets configuration file content
func (h *Handler) HandleGetConfig(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	h.mu.RLock()
	defer h.mu.RUnlock()

	// Read configuration file
	content, err := os.ReadFile(h.configFilePath)
	if err != nil {
		respondJSON(w, http.StatusInternalServerError, ErrorResponse{Error: fmt.Sprintf("Failed to read config file: %v", err)})
		return
	}

	// Parse TOML
	var metrics collector.Metrics
	if err := toml.Unmarshal(content, &metrics); err != nil {
		respondJSON(w, http.StatusInternalServerError, ErrorResponse{Error: fmt.Sprintf("Failed to parse TOML: %v", err)})
		return
	}

	response := ConfigResponse{
		FilePath: h.configFilePath,
		Content:  string(content),
		Metrics:  metrics,
	}

	respondJSON(w, http.StatusOK, response)
}

// SaveConfigRequest save configuration request
type SaveConfigRequest struct {
	Content string `json:"content"`
}

// HandleSaveConfig saves configuration file
func (h *Handler) HandleSaveConfig(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	h.mu.Lock()
	defer h.mu.Unlock()

	// Read request body
	body, err := io.ReadAll(r.Body)
	if err != nil {
		respondJSON(w, http.StatusBadRequest, ErrorResponse{Error: "Failed to read request body"})
		return
	}
	defer r.Body.Close()

	var req SaveConfigRequest
	if err := json.Unmarshal(body, &req); err != nil {
		respondJSON(w, http.StatusBadRequest, ErrorResponse{Error: "Invalid JSON"})
		return
	}

	// Validate TOML format
	var metrics collector.Metrics
	if err := toml.Unmarshal([]byte(req.Content), &metrics); err != nil {
		respondJSON(w, http.StatusBadRequest, ErrorResponse{Error: fmt.Sprintf("Invalid TOML format: %v", err)})
		return
	}

	// Backup original file
	backupPath := h.configFilePath + ".backup"
	if err := copyFile(h.configFilePath, backupPath); err != nil {
		// Don't fail if backup fails (file might not exist)
		_ = err
	}

	// Write new configuration
	if err := os.WriteFile(h.configFilePath, []byte(req.Content), 0644); err != nil {
		respondJSON(w, http.StatusInternalServerError, ErrorResponse{Error: fmt.Sprintf("Failed to write config: %v", err)})
		return
	}

	respondJSON(w, http.StatusOK, SuccessResponse{Message: "Configuration saved successfully"})
}

// HandleGetSQL queries SQL by fingerprint ID
func (h *Handler) HandleGetSQL(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	// Extract fingerprint_id from URL path
	fingerprintID := filepath.Base(r.URL.Path)
	if fingerprintID == "" || fingerprintID == "sql" {
		respondJSON(w, http.StatusBadRequest, ErrorResponse{Error: "fingerprint_id is required"})
		return
	}

	store := h.exporter.GetFingerprintStore()
	normalizedSQL, found := store.Get(fingerprintID)

	response := SQLQueryResponse{
		FingerprintID: fingerprintID,
		NormalizedSQL: normalizedSQL,
		Found:         found,
	}

	if !found {
		respondJSON(w, http.StatusNotFound, response)
		return
	}

	respondJSON(w, http.StatusOK, response)
}

// HandleGetAllSQL gets all SQL fingerprints
func (h *Handler) HandleGetAllSQL(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	store := h.exporter.GetFingerprintStore()
	allSQL := store.GetAll()

	respondJSON(w, http.StatusOK, allSQL)
}

// HandleGetTargets gets all targets (multi-target mode)
func (h *Handler) HandleGetTargets(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	if h.multiCollector == nil {
		respondJSON(w, http.StatusServiceUnavailable, ErrorResponse{Error: "Multi-target mode not enabled"})
		return
	}

	targets := h.multiCollector.GetAllTargets()
	response := TargetsListResponse{
		Targets: make([]TargetResponse, 0, len(targets)),
		Count:   len(targets),
	}

	// Get status for all targets
	status := h.multiCollector.GetTargetStatus()

	for _, target := range targets {
		tr := TargetResponse{
			Name:    target.Name,
			DSN:     collector.MaskDSN(target.DSN),
			Labels:  target.Labels,
			Enabled: target.Enabled,
		}
		// Access status
		if s, ok := status[target.Name]; ok {
			if up, ok := s["up"].(bool); ok {
				tr.Up = up
			}
			if lastErr, ok := s["last_error"].(error); ok && lastErr != nil {
				tr.LastError = lastErr.Error()
			}
			if lastScrape, ok := s["last_scrape"].(string); ok {
				tr.LastScrape = lastScrape
			}
		}
		response.Targets = append(response.Targets, tr)
	}

	respondJSON(w, http.StatusOK, response)
}

// AddTargetRequest add target request
type AddTargetRequest struct {
	Name    string            `json:"name"`
	DSN     string            `json:"dsn"`
	Labels  map[string]string `json:"labels"`
	Enabled bool              `json:"enabled"`
}

// HandleAddTarget adds a new target
func (h *Handler) HandleAddTarget(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	if h.multiCollector == nil {
		respondJSON(w, http.StatusServiceUnavailable, ErrorResponse{Error: "Multi-target mode not enabled"})
		return
	}

	body, err := io.ReadAll(r.Body)
	if err != nil {
		respondJSON(w, http.StatusBadRequest, ErrorResponse{Error: "Failed to read request body"})
		return
	}
	defer r.Body.Close()

	var req AddTargetRequest
	if err := json.Unmarshal(body, &req); err != nil {
		respondJSON(w, http.StatusBadRequest, ErrorResponse{Error: "Invalid JSON"})
		return
	}

	// Validate DSN
	if err := collector.ValidateDSN(req.DSN); err != nil {
		respondJSON(w, http.StatusBadRequest, ErrorResponse{Error: fmt.Sprintf("Invalid DSN: %v", err)})
		return
	}

	target := &collector.Target{
		Name:    req.Name,
		DSN:     req.DSN,
		Labels:  req.Labels,
		Enabled: req.Enabled,
	}

	if err := h.multiCollector.AddTarget(target); err != nil {
		respondJSON(w, http.StatusInternalServerError, ErrorResponse{Error: err.Error()})
		return
	}

	respondJSON(w, http.StatusCreated, SuccessResponse{Message: "Target added successfully"})
}

// HandleDeleteTarget deletes a target
func (h *Handler) HandleDeleteTarget(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodDelete {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	if h.multiCollector == nil {
		respondJSON(w, http.StatusServiceUnavailable, ErrorResponse{Error: "Multi-target mode not enabled"})
		return
	}

	// Extract target name from URL
	parts := strings.Split(r.URL.Path, "/")
	if len(parts) < 3 {
		respondJSON(w, http.StatusBadRequest, ErrorResponse{Error: "Target name is required"})
		return
	}
	targetName := parts[len(parts)-1]

	if err := h.multiCollector.RemoveTarget(targetName); err != nil {
		respondJSON(w, http.StatusInternalServerError, ErrorResponse{Error: err.Error()})
		return
	}

	respondJSON(w, http.StatusOK, SuccessResponse{Message: "Target deleted successfully"})
}

// HandleGetTargetStatus gets target status
func (h *Handler) HandleGetTargetStatus(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	if h.multiCollector == nil {
		respondJSON(w, http.StatusServiceUnavailable, ErrorResponse{Error: "Multi-target mode not enabled"})
		return
	}

	status := h.multiCollector.GetTargetStatus()
	respondJSON(w, http.StatusOK, status)
}

// HandleGetHealth returns health status
func (h *Handler) HandleGetHealth(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	health := map[string]interface{}{
		"status":    "healthy",
		"timestamp": "", // Will be filled by client
	}

	if h.multiCollector != nil {
		status := h.multiCollector.GetTargetStatus()
		health["targets"] = status
	}

	respondJSON(w, http.StatusOK, health)
}

// respondJSON returns JSON response
func respondJSON(w http.ResponseWriter, status int, data interface{}) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(data)
}

// copyFile copies a file
func copyFile(src, dst string) error {
	sourceFile, err := os.Open(src)
	if err != nil {
		return err
	}
	defer sourceFile.Close()

	destFile, err := os.Create(dst)
	if err != nil {
		return err
	}
	defer destFile.Close()

	_, err = io.Copy(destFile, sourceFile)
	return err
}
