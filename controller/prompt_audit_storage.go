package controller

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service/authz"
	"github.com/gin-gonic/gin"
)

func respondPromptAuditStorageError(c *gin.Context, err error) {
	switch err.Error() {
	case "invalid page", "invalid page size", "invalid event id", "invalid prompt audit content stage",
		"invalid import job", "encrypted archive importer is not configured", "invalid archive filename",
		"another archive upload is in progress", "duplicate archive volume", "archive upload staging exceeds 2 GiB",
		"too many archive volumes", "archive files are required", "only one archive creation window is supported",
		"invalid archive creation window", "migrate legacy audit bodies before exporting an archive",
		"active audit is missing its recovery payload", "unsupported prompt audit manifest version",
		"invalid content length", "archive content length mismatch", "archive content checksum mismatch",
		"content cache import cannot restore a database", "verified archive identity is required for content cache import",
		"content cache import requires a verified archive from this database", "invalid archive entry",
		"archive exceeds the 2 GiB viewing cache limit", "duplicate entry or trailing data in archive",
		"truncated archive entry", "invalid archive record", "invalid audit identity", "invalid archive blob",
		"cached content identity mismatch", "viewing cache is full (2 GiB)", "unexpected archive path",
		"truncated compression frame or trailing archive data", "content archive does not match its verified catalog entry",
		"content archive digest does not match its verified catalog entry", "missing or invalid archive checksum manifest",
		"archive source does not match the database snapshot", "archive checksum mismatch",
		"archive is not independently recoverable: a referenced body is missing",
		"viewing cache including metadata exceeds 2 GiB", "verified remote volumes are required",
		"invalid remote volume", "verified archive digest does not match", "archive recovery materials are incomplete",
		"prompt audit content row is missing":
		c.JSON(http.StatusOK, gin.H{"success": false, "message": err.Error()})
		return
	}
	logger.LogError(c, "prompt audit storage request failed: "+err.Error())
	c.JSON(http.StatusOK, gin.H{"success": false, "message": "An unexpected error occurred"})
}

func respondPromptAuditRead(c *gin.Context, data any, err error) {
	if errors.Is(err, model.ErrPromptAuditNotFound) {
		c.JSON(http.StatusNotFound, gin.H{"success": false, "message": err.Error()})
		return
	}
	if err != nil {
		respondPromptAuditStorageError(c, err)
		return
	}
	common.ApiSuccess(c, data)
}

func GetPromptAuditStorage(c *gin.Context) {
	data, err := model.GetCachedPromptAuditStorageStats(model.DB)
	if errors.Is(err, model.ErrPromptAuditStorageStatsUnavailable) {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": err.Error()})
		return
	}
	respondPromptAuditRead(c, data, err)
}

func ListPromptAuditArchives(c *gin.Context) {
	archives, err := model.ListPromptAuditArchives(model.DB)
	items := make([]gin.H, 0, len(archives))
	for _, archive := range archives {
		// A day package carries its volume manifest only once the catalog stamps
		// it verified; an empty column must serialize as [] rather than null so
		// list consumers can iterate it without a nil check.
		volumes := make([]model.PromptAuditArchiveVolume, 0)
		_ = common.UnmarshalJsonStr(string(archive.Volumes), &volumes)
		if volumes == nil {
			volumes = make([]model.PromptAuditArchiveVolume, 0)
		}
		items = append(items, gin.H{"archive": archive, "volumes": volumes})
	}
	respondPromptAuditRead(c, items, err)
}

func ListPromptAuditImports(c *gin.Context) {
	data, err := model.ListPromptAuditArchiveImports(model.DB)
	respondPromptAuditRead(c, data, err)
}

func ListPromptAuditImportedEvents(c *gin.Context) {
	page, err := strconv.Atoi(c.DefaultQuery("page", "1"))
	if err != nil || page < 1 || page > 100000 {
		common.ApiError(c, errors.New("invalid page"))
		return
	}
	size, err := strconv.Atoi(c.DefaultQuery("page_size", "50"))
	if err != nil || size < 1 || size > 200 {
		common.ApiError(c, errors.New("invalid page size"))
		return
	}
	items, total, err := model.ListPromptAuditImportedEvents(model.DB, c.Param("source"), page, size)
	respondPromptAuditRead(c, gin.H{"items": items, "total": total, "page": page, "page_size": size}, err)
}

func GetPromptAuditImportedEvent(c *gin.Context) {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || id <= 0 {
		common.ApiError(c, errors.New("invalid event id"))
		return
	}
	stage, err := promptAuditContentStageFromQuery(c)
	if err != nil {
		respondPromptAuditStorageError(c, err)
		return
	}
	canViewFull := authz.Can(c.GetInt("id"), c.GetInt("role"), authz.PromptAuditViewFullPrompt)
	if !canViewFull {
		stage = model.PromptAuditContentStageMetadata
	}
	data, err := model.GetPromptAuditImportedEventStage(model.DB, c.Param("source"), id, stage)
	if err == nil && canViewFull && stage != model.PromptAuditContentStageMetadata {
		model.RecordOperationAuditLog(c.GetInt("id"), c.GetInt("role"), "Viewed imported prompt audit content", c.ClientIP(), "prompt_audit.view_full_prompt", map[string]any{"source_id": c.Param("source"), "prompt_audit_id": id}, auditOperatorInfo(c), &model.AuditRequestInfo{Method: http.MethodGet, Route: c.FullPath(), Path: c.Request.URL.Path, Status: http.StatusOK, Success: true}, c)
	}
	respondPromptAuditRead(c, data, err)
}

type promptAuditImportFile struct {
	Name   string `json:"name"`
	Bytes  int64  `json:"bytes"`
	SHA256 string `json:"sha256"`
}
type promptAuditImportJob struct {
	ID        string                  `json:"id"`
	Status    string                  `json:"status"`
	CreatedAt int64                   `json:"created_at"`
	Files     []promptAuditImportFile `json:"files"`
	Message   string                  `json:"message,omitempty"`
}

var promptAuditImportName = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,199}$`)

func GetPromptAuditImportJob(c *gin.Context) {
	if !promptAuditImportName.MatchString(c.Param("id")) {
		common.ApiError(c, errors.New("invalid import job"))
		return
	}
	root := os.Getenv("PROMPT_AUDIT_IMPORT_DIR")
	if root == "" {
		common.ApiError(c, errors.New("encrypted archive importer is not configured"))
		return
	}
	path := filepath.Join(root, c.Param("id"), "status.json")
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		data, err = os.ReadFile(filepath.Join(root, c.Param("id"), "ready.json"))
	}
	if err != nil {
		respondPromptAuditStorageError(c, err)
		return
	}
	var job promptAuditImportJob
	if err := common.Unmarshal(data, &job); err != nil {
		respondPromptAuditStorageError(c, err)
		return
	}
	common.ApiSuccess(c, job)
}

func ImportPromptAuditArchive(c *gin.Context) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, model.PromptAuditImportCacheBytes+(16<<20))
	reader, err := c.Request.MultipartReader()
	if err != nil {
		respondPromptAuditStorageError(c, err)
		return
	}
	root := os.Getenv("PROMPT_AUDIT_IMPORT_DIR")
	job := promptAuditImportJob{ID: common.GetUUID(), Status: "queued", CreatedAt: common.GetTimestamp()}
	var directory string
	queued := false
	locked := false
	defer func() {
		if directory != "" && !queued {
			_ = os.RemoveAll(directory)
		}
		if locked {
			_ = os.Remove(filepath.Join(root, ".uploading"))
		}
	}()
	var total int64
	for {
		part, err := reader.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			respondPromptAuditStorageError(c, err)
			return
		}
		name := part.FileName()
		if part.FormName() != "files" || !promptAuditImportName.MatchString(name) {
			common.ApiError(c, errors.New("invalid archive filename"))
			return
		}
		if strings.HasSuffix(name, ".tar.zst") && directory == "" {
			if _, err := model.PromptAuditStorageSource(model.DB); err != nil {
				respondPromptAuditStorageError(c, err)
				return
			}
			data, err := model.ImportPromptAuditArchive(model.DB.WithContext(c.Request.Context()), part, false)
			if err != nil {
				respondPromptAuditStorageError(c, err)
				return
			}
			common.ApiSuccess(c, gin.H{"status": "done", "import": data})
			return
		}
		if root == "" {
			common.ApiError(c, errors.New("encrypted archive importer is not configured"))
			return
		}
		if directory == "" {
			if err := os.MkdirAll(root, 0700); err != nil {
				respondPromptAuditStorageError(c, err)
				return
			}
			if err := os.Mkdir(filepath.Join(root, ".uploading"), 0700); err != nil {
				common.ApiError(c, errors.New("another archive upload is in progress"))
				return
			}
			locked = true
			// Pending uploads have their own bounded staging budget and 24h expiry.
			err := filepath.WalkDir(root, func(path string, entry os.DirEntry, walkErr error) error {
				if walkErr != nil {
					return walkErr
				}
				if entry.IsDir() {
					return nil
				}
				info, err := entry.Info()
				if err != nil {
					return err
				}
				total += info.Size()
				return nil
			})
			if err != nil {
				_ = os.Remove(filepath.Join(root, ".uploading"))
				respondPromptAuditStorageError(c, err)
				return
			}
			directory = filepath.Join(root, job.ID)
			if err := os.Mkdir(directory, 0700); err != nil {
				respondPromptAuditStorageError(c, err)
				return
			}
		}
		file, err := os.OpenFile(filepath.Join(directory, name), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if err != nil {
			common.ApiError(c, errors.New("duplicate archive volume"))
			return
		}
		digest := sha256.New()
		count, copyErr := io.Copy(io.MultiWriter(file, digest), io.LimitReader(part, max(model.PromptAuditImportCacheBytes-total, 0)+1))
		closeErr := file.Close()
		total += count
		if copyErr != nil || closeErr != nil || total > model.PromptAuditImportCacheBytes {
			common.ApiError(c, errors.New("archive upload staging exceeds 2 GiB"))
			return
		}
		job.Files = append(job.Files, promptAuditImportFile{Name: name, Bytes: count, SHA256: hex.EncodeToString(digest.Sum(nil))})
		if len(job.Files) > 128 {
			common.ApiError(c, errors.New("too many archive volumes"))
			return
		}
	}
	if len(job.Files) == 0 {
		common.ApiError(c, errors.New("archive files are required"))
		return
	}
	data, err := common.Marshal(job)
	if err == nil {
		err = os.WriteFile(filepath.Join(directory, "ready.json.tmp"), data, 0600)
		if err == nil {
			err = os.Rename(filepath.Join(directory, "ready.json.tmp"), filepath.Join(directory, "ready.json"))
		}
	}
	if err != nil {
		respondPromptAuditStorageError(c, err)
		return
	}
	queued = true
	common.ApiSuccess(c, job)
}
