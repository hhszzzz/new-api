package corpus

import (
	"archive/tar"
	"bytes"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/klauspost/compress/zstd"
)

type Reader struct{ dir string }

type pendingRecordLocation struct {
	pack   string
	ref    string
	offset int64
	length int
}

// ReadPendingRecord uses an in-memory offset index to read one complete journal
// line. After sealing it follows the pack reference instead, so a detail query
// that loaded its SQL metadata just before publication can still finish.
func (s *Spooler) ReadPendingRecord(requestID string) (*CorpusRecord, error) {
	s.pendingMu.RLock()
	location, exists := s.pending[requestID]
	if !exists {
		s.pendingMu.RUnlock()
		return nil, os.ErrNotExist
	}
	if location.ref != "" {
		s.pendingMu.RUnlock()
		return s.ReadRecord(location.pack, location.ref)
	}
	if location.length < 1 || location.length > maxRecordBytes {
		s.pendingMu.RUnlock()
		return nil, ErrRecordTooLarge
	}
	journal := filepath.Join(s.cfg.Dir, "spool", strings.TrimSuffix(location.pack, ".tar"), "records.jsonl")
	file, err := os.Open(journal)
	s.pendingMu.RUnlock()
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			s.pendingMu.RLock()
			sealed, found := s.pending[requestID]
			s.pendingMu.RUnlock()
			if found && sealed.ref != "" {
				return s.ReadRecord(sealed.pack, sealed.ref)
			}
		}
		return nil, err
	}
	data := make([]byte, location.length)
	_, err = file.ReadAt(data, location.offset)
	err = errors.Join(err, file.Close())
	if err != nil {
		return nil, err
	}
	var record CorpusRecord
	if err := common.DecodeJsonUseNumber(bytes.NewReader(data), &record); err != nil {
		return nil, fmt.Errorf("decode staged corpus record: %w", err)
	}
	if record.RequestID != requestID {
		return nil, fmt.Errorf("staged corpus record identity mismatch")
	}
	return &record, nil
}

func NewReader(dir string) (*Reader, error) {
	if !filepath.IsAbs(dir) {
		return nil, fmt.Errorf("corpus reader directory must be absolute")
	}
	return &Reader{dir: filepath.Clean(dir)}, nil
}

func validPackName(name string) bool {
	if len(name) != 41 || !strings.HasPrefix(name, "corpus-") || !strings.HasSuffix(name, ".tar") || name[24] != '-' {
		return false
	}
	if _, err := time.Parse("2006-01-02-150405", name[7:24]); err != nil {
		return false
	}
	id, err := hex.DecodeString(name[25:37])
	return err == nil && len(id) == 6
}

// ReadRecord performs a fixed tar-header read and a single bounded ReadAt of
// the referenced compressed frame. It never scans tar members, index.json, or
// preceding frames. Decoding work is bounded by one frame (usually about 1 MiB).
func (r *Reader) ReadRecord(packName, ref string) (*CorpusRecord, error) {
	if !validPackName(packName) {
		return nil, fmt.Errorf("invalid corpus pack name")
	}
	parts := strings.Split(ref, ":")
	if len(parts) != 3 {
		return nil, fmt.Errorf("invalid corpus record reference")
	}
	offset, e1 := strconv.ParseInt(parts[0], 10, 64)
	length, e2 := strconv.ParseInt(parts[1], 10, 64)
	line, e3 := strconv.ParseInt(parts[2], 10, 64)
	if e1 != nil || e2 != nil || e3 != nil || offset < 0 || length < 1 || length > maxCompressedFrameBytes || line < 0 || line >= 1000000 {
		return nil, fmt.Errorf("invalid corpus record reference")
	}
	var file *os.File
	for _, directory := range []string{"ready", "hot"} {
		path := filepath.Join(r.dir, directory, packName)
		info, err := os.Lstat(path)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if !info.Mode().IsRegular() {
			return nil, fmt.Errorf("corpus pack must be a regular file")
		}
		file, err = os.Open(path)
		if errors.Is(err, os.ErrNotExist) {
			continue
		} // uploader moved ready -> hot
		if err != nil {
			return nil, err
		}
		break
	}
	if file == nil {
		return nil, os.ErrNotExist
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return nil, err
	}
	header, err := tar.NewReader(io.NewSectionReader(file, 0, 512)).Next()
	if err != nil {
		return nil, fmt.Errorf("read corpus data header: %w", err)
	}
	if header.Name != dataFileName || header.Typeflag != tar.TypeReg || header.Size < 0 || header.Size > info.Size()-512 || offset > header.Size || length > header.Size-offset {
		return nil, fmt.Errorf("corpus frame lies outside data member")
	}
	compressed := make([]byte, int(length))
	if _, err := file.ReadAt(compressed, 512+offset); err != nil {
		return nil, err
	}
	decoder, err := zstd.NewReader(bytes.NewReader(compressed), zstd.WithDecoderConcurrency(1), zstd.WithDecoderMaxMemory(maxRecordBytes), zstd.WithDecoderMaxWindow(maxRecordBytes))
	if err != nil {
		return nil, err
	}
	defer decoder.Close()
	data, err := io.ReadAll(io.LimitReader(decoder, maxRecordBytes+1))
	if err != nil {
		return nil, fmt.Errorf("decode corpus frame: %w", err)
	}
	if len(data) > maxRecordBytes {
		return nil, ErrRecordTooLarge
	}
	for range line {
		_, tail, ok := bytes.Cut(data, []byte{'\n'})
		if !ok {
			return nil, fmt.Errorf("corpus line is outside frame")
		}
		data = tail
	}
	data, _, terminated := bytes.Cut(data, []byte{'\n'})
	if !terminated || len(data) == 0 {
		return nil, fmt.Errorf("corpus line is outside frame")
	}
	var record CorpusRecord
	if err := common.DecodeJsonUseNumber(bytes.NewReader(data), &record); err != nil {
		return nil, fmt.Errorf("decode corpus sample: %w", err)
	}
	return &record, nil
}
