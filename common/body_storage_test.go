package common

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type bodyStorageSpillProbe struct {
	body     []byte
	cacheDir string
	after    int
	read     int
	sawSpill bool
}

func (r *bodyStorageSpillProbe) Read(p []byte) (int, error) {
	if !r.sawSpill && r.read >= r.after {
		entries, err := os.ReadDir(r.cacheDir)
		if err != nil {
			return 0, fmt.Errorf("read body cache directory: %w", err)
		}
		if len(entries) != 1 {
			return 0, fmt.Errorf("body was not spooled before reading beyond %d bytes", r.after)
		}
		info, err := entries[0].Info()
		if err != nil {
			return 0, fmt.Errorf("stat body cache file: %w", err)
		}
		if info.Size() != int64(r.after) {
			return 0, fmt.Errorf("spooled prefix has %d bytes, want %d", info.Size(), r.after)
		}
		r.sawSpill = true
	}
	if r.read == len(r.body) {
		return 0, io.EOF
	}
	n := copy(p, r.body[r.read:])
	r.read += n
	return n, nil
}

func TestUnknownLengthBodySpillsToDiskAfterThreshold(t *testing.T) {
	previous := GetDiskCacheConfig()
	cachePath := t.TempDir()
	SetDiskCacheConfig(DiskCacheConfig{Enabled: true, ThresholdMB: 1, MaxSizeMB: 4, Path: cachePath})
	t.Cleanup(func() { SetDiskCacheConfig(previous) })

	maxBytes := int64(2 << 20)
	prefix := bytes.Repeat([]byte{'a'}, (1<<20)+1)
	remaining := bytes.Repeat([]byte{'b'}, 64<<10)
	body := append(prefix, remaining...)
	stream := &bodyStorageSpillProbe{
		body:     body,
		cacheDir: filepath.Join(cachePath, diskCacheDir),
		after:    len(prefix),
	}
	stored, err := CreateBodyStorageFromReader(stream, -1, maxBytes)
	require.NoError(t, err)
	require.True(t, stream.sawSpill, "the body should be spooled before reading the remainder")
	require.NotNil(t, stored)
	require.True(t, stored.IsDisk())
	t.Cleanup(func() { require.NoError(t, stored.Close()) })

	body, err = stored.Bytes()
	require.NoError(t, err)
	assert.Equal(t, stream.body, body)
	require.NoError(t, stored.Close())

	tooLarge := bytes.Repeat([]byte{'x'}, int(maxBytes+1))
	oversizedStorage, err := CreateBodyStorageFromReader(bytes.NewReader(tooLarge), -1, maxBytes)
	require.ErrorIs(t, err, ErrRequestBodyTooLarge)
	assert.Nil(t, oversizedStorage)
	entries, err := os.ReadDir(filepath.Join(cachePath, diskCacheDir))
	require.NoError(t, err)
	assert.Empty(t, entries, "an oversized request must remove its partial cache file")

	// When maxBytes exceeds the disk-cache budget (e.g. default 128 MiB limit
	// with a smaller MaxSizeMB), requests within the remaining disk budget still
	// spool to disk, while larger valid requests reclaim the partial file and
	// finish in memory without exceeding the disk cap.
	largerLimit := int64(8 << 20)
	withinDiskBudget := bytes.Repeat([]byte{'c'}, 2<<20)
	spooledUnderLargerLimit, err := CreateBodyStorageFromReader(bytes.NewReader(withinDiskBudget), -1, largerLimit)
	require.NoError(t, err)
	require.True(t, spooledUnderLargerLimit.IsDisk())
	require.NoError(t, spooledUnderLargerLimit.Close())

	beyondDiskBudget := bytes.Repeat([]byte{'d'}, 5<<20)
	fallbackStorage, err := CreateBodyStorageFromReader(bytes.NewReader(beyondDiskBudget), -1, largerLimit)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, fallbackStorage.Close()) })
	assert.False(t, fallbackStorage.IsDisk())
	fallbackBytes, err := fallbackStorage.Bytes()
	require.NoError(t, err)
	assert.Equal(t, beyondDiskBudget, fallbackBytes)
	entries, err = os.ReadDir(filepath.Join(cachePath, diskCacheDir))
	require.NoError(t, err)
	assert.Empty(t, entries, "reclaimed partial spool file must not remain on disk")
}

func TestReplayableBodiesOverOneStorageKeepOwnCursors(t *testing.T) {
	previous := GetDiskCacheConfig()
	t.Cleanup(func() { SetDiskCacheConfig(previous) })
	payload := []byte(`{"model":"test-model","input":"` + strings.Repeat("x", 4<<10) + `"}`)
	for _, disk := range []bool{false, true} {
		t.Run(map[bool]string{false: "memory", true: "file"}[disk], func(t *testing.T) {
			SetDiskCacheConfig(DiskCacheConfig{Enabled: disk, ThresholdMB: 0, MaxSizeMB: 16, Path: t.TempDir()})
			storage, err := CreateBodyStorage(payload)
			require.NoError(t, err)
			t.Cleanup(func() { require.NoError(t, storage.Close()) })
			require.Equal(t, disk, storage.IsDisk())

			// The transport may still be writing attempt 1 when the retry loop
			// seeks the shared cursor and attempt 2 forwards the same body.
			first, err := http.NewRequest(http.MethodPost, "https://example.com", NewReplayableBodyReader(storage))
			require.NoError(t, err)
			head := make([]byte, len(payload)/2)
			_, err = io.ReadFull(first.Body, head)
			require.NoError(t, err)
			_, err = storage.Seek(0, io.SeekStart)
			require.NoError(t, err)
			secondBody := NewReplayableBodyReader(storage)
			second, err := http.NewRequest(http.MethodPost, "https://example.com", secondBody)
			require.NoError(t, err)
			sent, err := io.ReadAll(second.Body)
			require.NoError(t, err)
			assert.Equal(t, payload, sent)
			rest, err := io.ReadAll(first.Body)
			require.NoError(t, err)
			assert.Equal(t, payload, append(head, rest...))

			// Closing request bodies, as net/http does, keeps the storage for
			// GetBody replays and later attempts.
			require.NoError(t, first.Body.Close())
			require.NoError(t, second.Body.Close())
			_, err = first.Body.Read(make([]byte, 1))
			assert.ErrorIs(t, err, http.ErrBodyReadAfterClose)
			replay, err := secondBody.NewReader()
			require.NoError(t, err)
			replayed, err := io.ReadAll(replay)
			require.NoError(t, err)
			require.NoError(t, replay.Close())
			assert.Equal(t, payload, replayed)

			require.NoError(t, storage.Close())
			_, err = io.ReadAll(NewReplayableBodyReader(storage))
			assert.ErrorIs(t, err, ErrStorageClosed)
		})
	}
}

func TestUnmarshalBodyReusableNoCopySurvivesBodyReplacement(t *testing.T) {
	previous := GetDiskCacheConfig()
	t.Cleanup(func() { SetDiskCacheConfig(previous) })
	input := strings.Repeat("image-data", 32<<10)
	payload := []byte(`{"model":"first","input":"` + input + `","metadata":{"count":0,"enabled":false}}`)
	for _, disk := range []bool{false, true} {
		name := "memory"
		if disk {
			name = "file"
		}
		t.Run(name, func(t *testing.T) {
			SetDiskCacheConfig(DiskCacheConfig{Enabled: disk, ThresholdMB: 0, MaxSizeMB: 16, Path: t.TempDir()})
			storage, err := CreateBodyStorage(payload)
			require.NoError(t, err)
			t.Cleanup(func() { require.NoError(t, storage.Close()) })
			require.Equal(t, disk, storage.IsDisk())
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", bytes.NewReader(payload))
			c.Request.Header.Set("Content-Type", "application/json")
			c.Set(KeyBodyStorage, storage)
			var decoded struct {
				Model    string          `json:"model"`
				Input    string          `json:"input"`
				Metadata json.RawMessage `json:"metadata"`
			}
			require.NoError(t, UnmarshalBodyReusableNoCopy(c, &decoded))
			assert.Equal(t, "first", decoded.Model)
			assert.Equal(t, input, decoded.Input)
			assert.Equal(t, `{"count":0,"enabled":false}`, string(decoded.Metadata))
			replayed, err := io.ReadAll(c.Request.Body)
			require.NoError(t, err)
			assert.Equal(t, payload, replayed)
			replacement, err := CreateBodyStorage([]byte(`{"model":"second"}`))
			require.NoError(t, err)
			t.Cleanup(func() { require.NoError(t, replacement.Close()) })
			c.Set(KeyBodyStorage, replacement)
			require.NoError(t, storage.Close())
			var next map[string]any
			require.NoError(t, UnmarshalBodyReusableNoCopy(c, &next))
			assert.Equal(t, "second", next["model"])
			assert.Equal(t, "first", decoded.Model)
			assert.Equal(t, input, decoded.Input)
			assert.Equal(t, `{"count":0,"enabled":false}`, string(decoded.Metadata))
		})
	}
}

func TestMultipartBodyStorageReplaysFilesAndFields(t *testing.T) {
	previous := GetDiskCacheConfig()
	previousLimit := constant.MaxFileDownloadMB
	t.Cleanup(func() { SetDiskCacheConfig(previous); constant.MaxFileDownloadMB = previousLimit })
	constant.MaxFileDownloadMB = 1
	fileContents := bytes.Repeat([]byte("image"), 300000)
	var payload bytes.Buffer
	writer := multipart.NewWriter(&payload)
	require.NoError(t, writer.WriteField("tag", "one"))
	require.NoError(t, writer.WriteField("tag", "two"))
	part, err := writer.CreateFormFile("image", "image.png")
	require.NoError(t, err)
	_, err = part.Write(fileContents)
	require.NoError(t, err)
	require.NoError(t, writer.Close())
	for _, disk := range []bool{false, true} {
		t.Run(map[bool]string{false: "memory", true: "file"}[disk], func(t *testing.T) {
			SetDiskCacheConfig(DiskCacheConfig{Enabled: disk, ThresholdMB: 0, MaxSizeMB: 16, Path: t.TempDir()})
			storage, err := CreateBodyStorage(payload.Bytes())
			require.NoError(t, err)
			t.Cleanup(func() { require.NoError(t, storage.Close()) })
			require.Equal(t, disk, storage.IsDisk())
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/images/edits", bytes.NewReader(payload.Bytes()))
			c.Request.Header.Set("Content-Type", writer.FormDataContentType())
			c.Set(KeyBodyStorage, storage)
			form, err := ParseMultipartFormReusable(c)
			require.NoError(t, err)
			t.Cleanup(func() { require.NoError(t, form.RemoveAll()) })
			assert.Equal(t, []string{"one", "two"}, form.Value["tag"])
			require.Len(t, form.File["image"], 1)
			file, err := form.File["image"][0].Open()
			require.NoError(t, err)
			actual, err := io.ReadAll(file)
			require.NoError(t, err)
			require.NoError(t, file.Close())
			assert.Equal(t, fileContents, actual)
			// Upstream rebuilding may have replaced the multipart boundary.
			c.Request.Header.Set("Content-Type", "multipart/form-data; boundary=outbound")
			var fields map[string]any
			require.NoError(t, UnmarshalBodyReusableNoCopy(c, &fields))
			assert.Equal(t, map[string]any{"tag": []any{"one", "two"}}, fields)
			replay, err := io.ReadAll(c.Request.Body)
			require.NoError(t, err)
			assert.Equal(t, payload.Bytes(), replay)
		})
	}
}

func TestReusableJSONBodyRequiresOneCompleteValue(t *testing.T) {
	previous := GetDiskCacheConfig()
	t.Cleanup(func() { SetDiskCacheConfig(previous) })
	for _, contentType := range []string{"application/json", "multipart/form-data"} {
		for _, disk := range []bool{false, true} {
			for _, suffix := range []string{" \n\t", " {}", " null", " garbage"} {
				t.Run(contentType+"/"+map[bool]string{false: "memory", true: "file"}[disk]+"/"+suffix, func(t *testing.T) {
					SetDiskCacheConfig(DiskCacheConfig{Enabled: disk, ThresholdMB: 0, MaxSizeMB: 16, Path: t.TempDir()})
					body := `{"ignored":"` + strings.Repeat("a", 256<<10) + `","n":0}` + suffix
					c, _ := gin.CreateTestContext(httptest.NewRecorder())
					c.Request = httptest.NewRequest(http.MethodPost, "/body", strings.NewReader(body))
					c.Request.Header.Set("Content-Type", contentType)
					t.Cleanup(func() { CleanupBodyStorage(c) })
					var decoded struct {
						N *uint `json:"n"`
					}
					err := UnmarshalBodyReusableNoCopy(c, &decoded)
					if strings.TrimSpace(suffix) != "" {
						require.Error(t, err)
						return
					}
					require.NoError(t, err)
					require.NotNil(t, decoded.N)
					assert.Zero(t, *decoded.N)
				})
			}
		}
	}
}

func BenchmarkUnmarshalBodyReusableImageRequest(b *testing.B) {
	previous := GetDiskCacheConfig()
	SetDiskCacheConfig(DiskCacheConfig{Path: b.TempDir()})
	b.Cleanup(func() { SetDiskCacheConfig(previous) })
	payload := []byte(`{"model":"image-model","messages":[{"role":"user","content":[{"type":"image_url","image_url":{"url":"data:image/png;base64,` + strings.Repeat("A", 1<<20) + `"}}]}]}`)
	for _, mode := range []string{"memory_copy", "memory_no_copy", "file_read_all", "file_stream"} {
		b.Run(mode, func(b *testing.B) {
			var storage BodyStorage
			if strings.HasPrefix(mode, "file") {
				var err error
				storage, err = newDiskStorage(payload, GetDiskCachePath())
				require.NoError(b, err)
			} else {
				storage = newMemoryStorage(payload)
			}
			b.Cleanup(func() { require.NoError(b, storage.Close()) })
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", bytes.NewReader(payload))
			c.Request.Header.Set("Content-Type", "application/json")
			c.Set(KeyBodyStorage, storage)
			b.SetBytes(int64(len(payload)))
			b.ReportAllocs()
			for b.Loop() {
				var request dto.GeneralOpenAIRequest
				var err error
				switch mode {
				case "memory_no_copy":
					err = UnmarshalBodyReusableNoCopy(c, &request)
				case "file_read_all":
					var data []byte
					data, err = storage.Bytes()
					if err == nil {
						err = Unmarshal(data, &request)
					}
				default:
					err = UnmarshalBodyReusable(c, &request)
				}
				require.NoError(b, err)
			}
		})
	}
}

func BenchmarkMultipartBodyStorage(b *testing.B) {
	previous := GetDiskCacheConfig()
	previousLimit := constant.MaxFileDownloadMB
	SetDiskCacheConfig(DiskCacheConfig{Path: b.TempDir()})
	constant.MaxFileDownloadMB = 1
	b.Cleanup(func() { SetDiskCacheConfig(previous); constant.MaxFileDownloadMB = previousLimit })
	var payload bytes.Buffer
	writer := multipart.NewWriter(&payload)
	require.NoError(b, writer.WriteField("model", "image-model"))
	part, err := writer.CreateFormFile("image", "image.png")
	require.NoError(b, err)
	_, err = io.Copy(part, strings.NewReader(strings.Repeat("A", 8<<20)))
	require.NoError(b, err)
	require.NoError(b, writer.Close())
	storage, err := newDiskStorage(payload.Bytes(), GetDiskCachePath())
	require.NoError(b, err)
	b.Cleanup(func() { require.NoError(b, storage.Close()) })
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/images/edits", nil)
	c.Request.Header.Set("Content-Type", writer.FormDataContentType())
	c.Set(KeyBodyStorage, storage)
	for _, mode := range []string{"file_read_all", "file_stream"} {
		b.Run(mode, func(b *testing.B) {
			b.SetBytes(storage.Size())
			b.ReportAllocs()
			for b.Loop() {
				var form *multipart.Form
				if mode == "file_read_all" {
					body, err := storage.Bytes()
					require.NoError(b, err)
					form, err = multipart.NewReader(bytes.NewReader(body), writer.Boundary()).ReadForm(multipartMemoryLimit())
					require.NoError(b, err)
				} else {
					var err error
					form, err = ParseMultipartFormReusable(c)
					require.NoError(b, err)
				}
				require.NoError(b, form.RemoveAll())
			}
		})
	}
}
