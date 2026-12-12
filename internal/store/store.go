package store

import (
	"bytes"
	"compress/gzip"
	"context"
	"database/sql"
	"encoding/gob"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"unicode/utf8"

	"fontlens/internal/coverage"
	"fontlens/internal/fonts"
	_ "modernc.org/sqlite"
)

const (
	faceVersion     = 15
	coverageVersion = 12
)

var gzipReaders sync.Pool
var gzipWriters sync.Pool

const saveFacesSQL = `INSERT INTO faces(path,size,modified,version,payload) VALUES(?,?,?,?,?)
	ON CONFLICT(path) DO UPDATE SET size=excluded.size, modified=excluded.modified,
	version=excluded.version, payload=excluded.payload`

type Store struct {
	db   *sql.DB
	path string
}

type cachedFaces struct {
	size, modified int64
	payload        []byte
}

type FaceCache struct{ files map[string]cachedFaces }

type FaceRecord struct {
	Path           string
	Size, Modified int64
	Faces          []fonts.Entry
}

func (s *Store) SaveFacesBatch(ctx context.Context, records []FaceRecord) error {
	if len(records) == 0 {
		return nil
	}
	payloads := make([][]byte, len(records))
	for i, record := range records {
		if err := ctx.Err(); err != nil {
			return err
		}
		var err error
		payloads[i], err = encodeFaces(record.Faces)
		if err != nil {
			return err
		}
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	statement, err := tx.PrepareContext(ctx, saveFacesSQL)
	if err != nil {
		return err
	}
	defer statement.Close()
	for i, record := range records {
		_, err = statement.ExecContext(ctx, record.Path, record.Size, record.Modified, faceVersion, payloads[i])
		if err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Store) LoadFaces(ctx context.Context, paths ...string) (*FaceCache, error) {
	query := `SELECT path,size,modified,payload FROM faces WHERE version=?`
	args := []any{faceVersion}
	if len(paths) > 0 {
		query += ` AND path IN (?` + strings.Repeat(",?", len(paths)-1) + `)`
		for _, path := range paths {
			args = append(args, path)
		}
	}
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	cache := &FaceCache{files: make(map[string]cachedFaces)}
	for rows.Next() {
		var path string
		var file cachedFaces
		if err := rows.Scan(&path, &file.size, &file.modified, &file.payload); err != nil {
			return nil, err
		}
		cache.files[path] = file
	}
	return cache, rows.Err()
}

func (c *FaceCache) Faces(path string, size, modified int64) ([]fonts.Entry, bool) {
	record := FaceRecord{Path: path, Size: size, Modified: modified}
	found := c.Lookup(&record)
	return record.Faces, found
}

func (c *FaceCache) Lookup(record *FaceRecord) bool {
	file, found := c.files[record.Path]
	if !found || file.size != record.Size || file.modified != record.Modified {
		return false
	}
	record.Faces, found = decodeFaces(file.payload)
	return found
}

func encodeFaces(faces []fonts.Entry) ([]byte, error) {
	for _, face := range faces {
		if !utf8.ValidString(face.Path) || !utf8.ValidString(face.Format) || !utf8.ValidString(face.FullName) || !utf8.ValidString(face.Family) {
			return encode(faces)
		}
	}
	return json.Marshal(faces)
}

func decodeFaces(payload []byte) ([]fonts.Entry, bool) {
	var faces []fonts.Entry
	var err error
	if bytes.HasPrefix(payload, []byte{0x1f, 0x8b}) {
		err = decode(payload, &faces)
	} else {
		err = json.Unmarshal(payload, &faces)
	}
	if err != nil {
		return nil, false
	}
	return faces, true
}

func Open(path string) (*Store, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, err
	}
	if _, err = db.Exec(`CREATE TABLE IF NOT EXISTS faces (
		path TEXT PRIMARY KEY, size INTEGER NOT NULL, modified INTEGER NOT NULL,
		version INTEGER NOT NULL, payload BLOB NOT NULL
	)`); err != nil {
		db.Close()
		return nil, err
	}
	if _, err = db.Exec(`CREATE TABLE IF NOT EXISTS coverage (
		key TEXT PRIMARY KEY, version INTEGER NOT NULL, payload BLOB NOT NULL
	)`); err != nil {
		db.Close()
		return nil, err
	}
	db.SetMaxOpenConns(1)
	return &Store{db: db, path: path}, nil
}

func (s *Store) Close() error { return s.db.Close() }

func (s *Store) Size() (int64, error) {
	info, err := os.Stat(s.path)
	if err != nil {
		return 0, err
	}
	return info.Size(), nil
}

type CacheKeys struct {
	Files    map[string]struct{}
	Coverage map[string]struct{}
}

func (s *Store) CacheKeys(ctx context.Context) (CacheKeys, error) {
	keys := CacheKeys{Files: make(map[string]struct{}), Coverage: make(map[string]struct{})}
	rows, err := s.db.QueryContext(ctx, `SELECT path,0 FROM faces WHERE version=? UNION ALL SELECT key,1 FROM coverage WHERE version=?`, faceVersion, coverageVersion)
	if err != nil {
		return CacheKeys{}, err
	}
	defer rows.Close()
	for rows.Next() {
		var key string
		var isCoverage bool
		if err := rows.Scan(&key, &isCoverage); err != nil {
			return CacheKeys{}, err
		}
		if isCoverage {
			keys.Coverage[key] = struct{}{}
		} else {
			keys.Files[key] = struct{}{}
		}
	}
	return keys, rows.Err()
}

func (s *Store) Prune(ctx context.Context, stale CacheKeys) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, group := range []struct {
		query string
		keys  map[string]struct{}
	}{
		{`DELETE FROM faces WHERE path=?`, stale.Files},
		{`DELETE FROM coverage WHERE key=?`, stale.Coverage},
	} {
		if len(group.keys) == 0 {
			continue
		}
		statement, err := tx.PrepareContext(ctx, group.query)
		if err != nil {
			return err
		}
		defer statement.Close()
		for key := range group.keys {
			if _, err := statement.ExecContext(ctx, key); err != nil {
				return err
			}
		}
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM faces WHERE version < ?`, faceVersion); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM coverage WHERE version < ?`, coverageVersion); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	var compact bool
	if err := s.db.QueryRowContext(ctx, `SELECT freelist_count * page_size >= 4194304 AND freelist_count * 4 >= page_count
		FROM pragma_freelist_count, pragma_page_size, pragma_page_count`).Scan(&compact); err != nil {
		return err
	}
	if compact {
		_, err = s.db.ExecContext(ctx, `VACUUM`)
	}
	return err
}

func (s *Store) Clear() error {
	_, err := s.db.Exec(`DELETE FROM faces; DELETE FROM coverage; VACUUM`)
	return err
}

func (s *Store) PruneCoverage(suffix string) error {
	_, err := s.db.Exec(`DELETE FROM coverage WHERE key NOT LIKE ?`, "%"+suffix)
	return err
}

func (s *Store) Faces(path string, size, modified int64) ([]fonts.Entry, bool) {
	var payload []byte
	err := s.db.QueryRow(`SELECT payload FROM faces WHERE path=? AND size=? AND modified=? AND version=?`, path, size, modified, faceVersion).Scan(&payload)
	if err != nil {
		return nil, false
	}
	return decodeFaces(payload)
}

func (s *Store) SaveFaces(path string, size, modified int64, faces []fonts.Entry) error {
	payload, err := encodeFaces(faces)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(saveFacesSQL, path, size, modified, faceVersion, payload)
	return err
}

func (s *Store) Coverage(key string) (coverage.Result, bool) {
	var payload []byte
	err := s.db.QueryRow(`SELECT payload FROM coverage WHERE key=? AND version=?`, key, coverageVersion).Scan(&payload)
	if err != nil {
		return coverage.Result{}, false
	}
	var result coverage.Result
	if decode(payload, &result) != nil {
		return coverage.Result{}, false
	}
	return result, true
}

func (s *Store) SaveCoverage(ctx context.Context, key string, result coverage.Result) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	payload, err := encode(result)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `INSERT INTO coverage(key,version,payload) VALUES(?,?,?)
		ON CONFLICT(key) DO UPDATE SET version=excluded.version, payload=excluded.payload`, key, coverageVersion, payload)
	return err
}

func encode(value any) ([]byte, error) {
	var buffer bytes.Buffer
	zip, _ := gzipWriters.Get().(*gzip.Writer)
	if zip == nil {
		var err error
		zip, err = gzip.NewWriterLevel(&buffer, gzip.BestSpeed)
		if err != nil {
			return nil, err
		}
	} else {
		zip.Reset(&buffer)
	}
	defer gzipWriters.Put(zip)
	if err := gob.NewEncoder(zip).Encode(value); err != nil {
		zip.Close()
		return nil, err
	}
	if err := zip.Close(); err != nil {
		return nil, err
	}
	return buffer.Bytes(), nil
}

func decode(payload []byte, value any) error {
	zip, _ := gzipReaders.Get().(*gzip.Reader)
	var err error
	if zip == nil {
		zip, err = gzip.NewReader(bytes.NewReader(payload))
	} else {
		err = zip.Reset(bytes.NewReader(payload))
	}
	if err != nil {
		return err
	}
	defer func() {
		zip.Close()
		gzipReaders.Put(zip)
	}()
	if err := gob.NewDecoder(zip).Decode(value); err != nil {
		return fmt.Errorf("cache decode: %w", err)
	}
	return nil
}
