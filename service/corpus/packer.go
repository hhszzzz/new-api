package corpus

import (
	"archive/tar"
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/klauspost/compress/zstd"
)

const dataFileName = "data.jsonl.zst"

type stagedRecord struct {
	requestID  string
	sessionKey string
	ts         int64
	offset     int64
	length     int
}

type stagingPack struct {
	dir          string
	name         string
	createdAt    time.Time
	records      []stagedRecord
	ids          map[string]struct{}
	media        map[string]string // sha256 -> archive-relative path
	journalBytes int64
	rawBytes     int64
}

func (s *Spooler) recoverStaging() ([]*stagingPack, error) {
	entries, err := os.ReadDir(filepath.Join(s.cfg.Dir, "spool"))
	if err != nil {
		return nil, err
	}
	var pending []*stagingPack
	for _, entry := range entries {
		if !validPackName(entry.Name() + ".tar") {
			continue
		}
		if !entry.IsDir() || entry.Type()&os.ModeSymlink != 0 {
			return nil, fmt.Errorf("invalid corpus staging directory")
		}
		dir := filepath.Join(s.cfg.Dir, "spool", entry.Name())
		info, err := entry.Info()
		if err != nil {
			return nil, err
		}
		pack := &stagingPack{dir: dir, name: entry.Name() + ".tar", createdAt: info.ModTime().UTC(), ids: make(map[string]struct{}), media: make(map[string]string)}
		wantedMedia := make(map[string]string)
		// These files are derived, so an interrupted pack can rebuild them from
		// its journal without requiring extra disk space for stale copies.
		for _, path := range []string{filepath.Join(dir, dataFileName), filepath.Join(s.cfg.Dir, "ready", pack.name+".partial")} {
			if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
				return nil, err
			}
		}
		journal, err := os.OpenFile(filepath.Join(dir, "records.jsonl"), os.O_RDWR, 0600)
		if errors.Is(err, os.ErrNotExist) {
			if err := os.RemoveAll(dir); err != nil {
				return nil, err
			}
			continue
		}
		if err != nil {
			return nil, err
		}
		scanner := bufio.NewScanner(journal)
		scanner.Buffer(make([]byte, 64<<10), maxRecordBytes+1)
		scanner.Split(completeJSONLines)
		for scanner.Scan() {
			line := scanner.Bytes()
			var header struct {
				RequestID  string     `json:"request_id"`
				SessionKey string     `json:"session_key"`
				TS         int64      `json:"ts"`
				MediaRefs  []MediaRef `json:"media_refs"`
			}
			if err := common.Unmarshal(line, &header); err != nil {
				journal.Close()
				return nil, fmt.Errorf("invalid corpus staging record: %w", err)
			}
			if header.RequestID == "" || len(header.RequestID) > 512 || len(header.SessionKey) > 4096 {
				journal.Close()
				return nil, fmt.Errorf("invalid corpus staging identity")
			}
			if _, duplicate := pack.ids[header.RequestID]; duplicate {
				journal.Close()
				return nil, ErrDuplicateRequest
			}
			pack.ids[header.RequestID] = struct{}{}
			pack.records = append(pack.records, stagedRecord{requestID: header.RequestID, sessionKey: header.SessionKey, ts: header.TS, offset: pack.journalBytes, length: len(line) + 1})
			for _, media := range header.MediaRefs {
				if media.SHA256 == "" {
					continue
				}
				decoded, err := hex.DecodeString(media.SHA256)
				if err != nil || len(decoded) != sha256.Size || strings.ToLower(media.SHA256) != media.SHA256 || !strings.HasPrefix(media.Path, "media/"+media.SHA256+".") || path.Clean(media.Path) != media.Path {
					journal.Close()
					return nil, fmt.Errorf("invalid corpus media reference in staging record")
				}
				if existing, ok := wantedMedia[media.SHA256]; ok && existing != media.Path {
					journal.Close()
					return nil, fmt.Errorf("conflicting corpus media paths in staging records")
				}
				wantedMedia[media.SHA256] = media.Path
			}
			pack.journalBytes += int64(len(line) + 1)
		}
		if err := scanner.Err(); err != nil {
			journal.Close()
			return nil, err
		}
		err = errors.Join(journal.Truncate(pack.journalBytes), journal.Sync(), journal.Close())
		if err != nil {
			return nil, err
		}
		if len(pack.records) == 0 {
			if err := os.RemoveAll(dir); err != nil {
				return nil, err
			}
			continue
		}
		media, err := os.ReadDir(filepath.Join(dir, "media"))
		if err != nil {
			return nil, err
		}
		pack.rawBytes = pack.journalBytes
		for _, entry := range media {
			// Temp files from an interrupted atomic media write are disposable.
			if strings.HasPrefix(entry.Name(), ".corpus-") {
				if err := os.Remove(filepath.Join(dir, "media", entry.Name())); err != nil {
					return nil, err
				}
				continue
			}
			hash, _, ok := strings.Cut(entry.Name(), ".")
			decoded, err := hex.DecodeString(hash)
			if !ok || err != nil || len(decoded) != sha256.Size || !entry.Type().IsRegular() || entry.Type()&os.ModeSymlink != 0 {
				return nil, fmt.Errorf("invalid staged corpus media")
			}
			if expected, used := wantedMedia[hash]; !used {
				if err := os.Remove(filepath.Join(dir, "media", entry.Name())); err != nil {
					return nil, err
				}
				continue
			} else if expected != "media/"+entry.Name() {
				return nil, fmt.Errorf("staged corpus media path does not match its record")
			}
			info, err := entry.Info()
			if err != nil {
				return nil, err
			}
			if info.Size() < 0 || info.Size() > maxRecordBytes {
				return nil, fmt.Errorf("staged corpus media exceeds the supported size")
			}
			file, err := os.Open(filepath.Join(dir, "media", entry.Name()))
			if err != nil {
				return nil, err
			}
			checksum := sha256.New()
			_, hashErr := io.Copy(checksum, io.LimitReader(file, maxRecordBytes+1))
			hashErr = errors.Join(hashErr, file.Close())
			if hashErr != nil {
				return nil, hashErr
			}
			if hex.EncodeToString(checksum.Sum(nil)) != hash {
				return nil, fmt.Errorf("staged corpus media checksum mismatch")
			}
			pack.media[hash] = "media/" + entry.Name()
			pack.rawBytes += info.Size()
		}
		if len(pack.media) != len(wantedMedia) {
			return nil, fmt.Errorf("staged corpus record references missing media")
		}
		for _, record := range pack.records {
			s.pending[record.requestID] = pendingRecordLocation{pack: pack.name, offset: record.offset, length: record.length}
		}
		pending = append(pending, pack)
	}
	return pending, nil
}

func completeJSONLines(data []byte, atEOF bool) (int, []byte, error) {
	if i := bytes.IndexByte(data, '\n'); i >= 0 {
		return i + 1, data[:i], nil
	}
	if atEOF {
		return len(data), nil, nil
	} // interrupted final append
	return 0, nil, nil
}

type frameWriter struct {
	file            *os.File
	encoder         *zstd.Encoder
	disk            diskBudget
	index           *PackIndex
	raw             []byte
	ids             []string
	compressedBytes int64
	lineNumber      int
}

func (w *frameWriter) flush() error {
	if len(w.raw) == 0 {
		return nil
	}
	frame := w.encoder.EncodeAll(w.raw, nil)
	if len(frame) > maxCompressedFrameBytes {
		return ErrRecordTooLarge
	}
	if err := w.disk.check(int64(len(frame))); err != nil {
		return err
	}
	if _, err := w.file.Write(frame); err != nil {
		return err
	}
	w.index.Frames = append(w.index.Frames, Frame{Offset: w.compressedBytes, Length: int64(len(frame)), RawBytes: int64(len(w.raw)), FirstLine: w.lineNumber, LineCount: len(w.ids)})
	for i, id := range w.ids {
		w.index.Records[id] = strconv.FormatInt(w.compressedBytes, 10) + ":" + strconv.Itoa(len(frame)) + ":" + strconv.Itoa(i)
	}
	w.compressedBytes += int64(len(frame))
	w.lineNumber += len(w.ids)
	w.raw = w.raw[:0]
	w.ids = w.ids[:0]
	return nil
}

func (s *Spooler) seal(pack *stagingPack) error {
	if len(pack.records) == 0 {
		return os.RemoveAll(pack.dir)
	}
	slices.SortStableFunc(pack.records, func(a, b stagedRecord) int {
		if order := strings.Compare(a.sessionKey, b.sessionKey); order != 0 {
			return order
		}
		if a.ts < b.ts {
			return -1
		}
		if a.ts > b.ts {
			return 1
		}
		return strings.Compare(a.requestID, b.requestID)
	})
	dataPath := filepath.Join(pack.dir, dataFileName)
	// Previous failed attempts may have left a partial compressed stream.
	if err := os.Remove(dataPath); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	partial := filepath.Join(s.cfg.Dir, "ready", pack.name+".partial")
	if err := os.Remove(partial); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	defer os.Remove(dataPath)
	defer os.Remove(partial)
	input, err := os.Open(filepath.Join(pack.dir, "records.jsonl"))
	if err != nil {
		return err
	}
	defer input.Close()
	output, err := os.OpenFile(dataPath, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer output.Close()
	encoder, err := zstd.NewWriter(nil, zstd.WithEncoderConcurrency(1), zstd.WithEncoderLevel(zstd.SpeedDefault), zstd.WithWindowSize(1<<20))
	if err != nil {
		return err
	}
	defer encoder.Close()
	index := &PackIndex{Version: 1, DataFile: dataFileName, DataOffset: 512, Records: make(map[string]string, len(pack.records))}
	writer := frameWriter{file: output, encoder: encoder, disk: s.disk, index: index}
	for _, record := range pack.records {
		if len(writer.raw) > 0 && len(writer.raw)+record.length > s.cfg.FrameRawBytes {
			if err := writer.flush(); err != nil {
				return err
			}
		}
		start := len(writer.raw)
		writer.raw = append(writer.raw, make([]byte, record.length)...)
		if _, err := input.ReadAt(writer.raw[start:], record.offset); err != nil {
			return err
		}
		writer.ids = append(writer.ids, record.requestID)
	}
	if err := writer.flush(); err != nil {
		return err
	}
	if err := output.Sync(); err != nil {
		return err
	}
	indexJSON, err := common.Marshal(index)
	if err != nil {
		return err
	}
	mediaPaths := make([]string, 0, len(pack.media))
	for _, path := range pack.media {
		mediaPaths = append(mediaPaths, path)
	}
	slices.Sort(mediaPaths)
	paths := append([]string{dataFileName}, mediaPaths...)
	var tarBytes int64 = 1024 // two end-of-archive blocks
	for _, path := range paths {
		info, err := os.Stat(filepath.Join(pack.dir, filepath.FromSlash(path)))
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("invalid corpus pack member")
		}
		tarBytes += 512 + (info.Size()+511)/512*512
	}
	tarBytes += 512 + (int64(len(indexJSON))+511)/512*512
	// Reserve the whole tar before copying any member. Including the complete
	// staging tree in this check accounts for peak usage during finalization.
	if err := s.disk.check(tarBytes); err != nil {
		return err
	}
	file, err := os.OpenFile(partial, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer file.Close()
	digest := sha256.New()
	archive := tar.NewWriter(io.MultiWriter(file, digest))
	for _, path := range paths {
		member, err := os.Open(filepath.Join(pack.dir, filepath.FromSlash(path)))
		if err != nil {
			archive.Close()
			return err
		}
		info, err := member.Stat()
		if err == nil {
			err = archive.WriteHeader(&tar.Header{Name: path, Mode: 0600, Size: info.Size(), ModTime: pack.createdAt, Typeflag: tar.TypeReg, Format: tar.FormatUSTAR})
		}
		if err == nil {
			_, err = io.CopyN(archive, member, info.Size())
		}
		err = errors.Join(err, member.Close())
		if err != nil {
			archive.Close()
			return err
		}
	}
	if err := archive.WriteHeader(&tar.Header{Name: "index.json", Mode: 0600, Size: int64(len(indexJSON)), ModTime: pack.createdAt, Typeflag: tar.TypeReg, Format: tar.FormatUSTAR}); err != nil {
		archive.Close()
		return err
	}
	if _, err := archive.Write(indexJSON); err != nil {
		archive.Close()
		return err
	}
	if err := errors.Join(archive.Close(), file.Sync()); err != nil {
		return err
	}
	info, err := file.Stat()
	if err != nil {
		return err
	}
	if info.Size() != tarBytes {
		return fmt.Errorf("corpus tar size differs from reservation")
	}
	if err := file.Close(); err != nil {
		return err
	}
	meta := PackMeta{PackName: pack.name, RecordCount: len(pack.records), MediaCount: len(pack.media), Bytes: info.Size(), SHA256: hex.EncodeToString(digest.Sum(nil)), CreatedAt: pack.createdAt.UTC()}
	metaJSON, err := common.Marshal(meta)
	if err != nil {
		return err
	}
	// Check the sidecar's space before making the completed tar visible.
	if err := s.disk.check(int64(len(metaJSON))); err != nil {
		return err
	}
	readyPath := filepath.Join(s.cfg.Dir, "ready", pack.name)
	if err := os.Rename(partial, readyPath); err != nil {
		return err
	}
	if err := syncDirectory(filepath.Dir(readyPath)); err != nil {
		return err
	}
	metaPath := strings.TrimSuffix(readyPath, ".tar") + ".meta.json"
	if err := s.disk.writeFile(metaPath, metaJSON); err != nil {
		return err
	}
	if s.cfg.OnPackReady != nil {
		if err := s.notifyPack(meta, index); err != nil {
			return err
		}
	}
	// Retain the latest sealed pack's offsets until the next publication. This
	// bridges metadata reads racing with OnPackReady without retaining bodies or
	// accumulating an index of all archived history.
	s.pendingMu.Lock()
	for requestID, location := range s.pending {
		if location.pack == s.lastSealed && location.pack != pack.name {
			delete(s.pending, requestID)
		}
	}
	for requestID, ref := range index.Records {
		s.pending[requestID] = pendingRecordLocation{pack: pack.name, ref: ref}
	}
	s.lastSealed = pack.name
	s.pendingMu.Unlock()
	if err := os.RemoveAll(pack.dir); err != nil {
		return err
	}
	if err := syncDirectory(filepath.Dir(pack.dir)); err != nil {
		return err
	}
	s.packs.Add(1)
	return nil
}

func (s *Spooler) notifyPack(meta PackMeta, index *PackIndex) (err error) {
	defer func() {
		if recover() != nil {
			err = fmt.Errorf("corpus pack callback panicked")
		}
	}()
	s.cfg.OnPackReady(meta, index)
	return nil
}
