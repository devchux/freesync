package managed

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/devchux/freesync/internal/database"
	"github.com/devchux/freesync/internal/database/sqlite/dbsql"
	"github.com/devchux/freesync/internal/storage"
)

const (
	writeSessionLifetime   = 24 * time.Hour
	writeSessionBlockLimit = 1 << 20
)

func (s *Server) writeSession(w http.ResponseWriter, r *http.Request, drive, member, key string) error {
	ctx := r.Context()
	query := r.URL.Query()
	now := time.Now()
	id := query.Get("session")
	q := s.queries()
	if id == "" && r.Method == http.MethodPost {
		base := query.Get("revision")
		if _, _, err := s.writeBase(ctx, drive, member, key, base, "", false); err != nil {
			return err
		}
		id = secret()
		if err := q.CreateManagedWriteSession(ctx, dbsql.CreateManagedWriteSessionParams{
			ID: id, Drive: drive, Member: member, Path: key, BaseRevision: base,
			ExpiresAt: now.Add(writeSessionLifetime).Unix(),
		}); err != nil {
			return err
		}
		return json.NewEncoder(w).Encode(id)
	}

	session, err := q.GetManagedWriteSession(ctx, dbsql.GetManagedWriteSessionParams{ID: id, Drive: drive, Member: member})
	if err != nil {
		return err
	}
	if session.Path != key || session.ExpiresAt <= now.Unix() {
		return storage.ErrFileChanged
	}
	switch r.Method {
	case http.MethodPut:
		sequence, sequenceErr := strconv.ParseInt(query.Get("sequence"), 10, 64)
		offset, offsetErr := strconv.ParseInt(query.Get("offset"), 10, 64)
		if sequenceErr != nil || offsetErr != nil || offset < 0 || sequence < 0 {
			return fs.ErrInvalid
		}
		payload, err := io.ReadAll(http.MaxBytesReader(w, r.Body, writeSessionBlockLimit))
		if err != nil || int64(len(payload)) > math.MaxInt64-offset {
			return fs.ErrInvalid
		}
		hash := sha256.Sum256(payload)
		fingerprint := hex.EncodeToString(hash[:])
		if sequence < session.NextSequence {
			blocks, err := q.ListManagedWriteBlocks(ctx, id)
			if err != nil {
				return err
			}
			if sequence < int64(len(blocks)) {
				block := blocks[sequence]
				if block.SequenceNumber == sequence && block.ByteOffset == offset && block.ByteLength == int64(len(payload)) &&
					(len(payload) == 0 || strings.HasSuffix(block.ObjectKey, "-"+fingerprint)) {
					return nil
				}
			}
			return storage.ErrFileChanged
		}
		if sequence != session.NextSequence || session.PublishedRevision != "" {
			return storage.ErrFileChanged
		}
		block := dbsql.InsertManagedWriteBlockParams{ByteOffset: offset, ByteLength: int64(len(payload))}
		// An empty write-session operation represents a truncate to offset.
		if len(payload) != 0 {
			block.ObjectKey = objectPrefix + "staging/" + id + "/" + secret() + "-" + fingerprint
			if err := s.Contents.New(ctx, block.ObjectKey, bytes.NewReader(payload)); err != nil {
				return err
			}
		}
		return database.AppendManagedWriteBlock(ctx, s.DB, s.DatabaseType, dbsql.AdvanceManagedWriteSessionParams{
			ID: id, Drive: drive, Member: member, ExpectedSequence: sequence,
			Now: now.Unix(), NewExpiry: now.Add(writeSessionLifetime).Unix(),
		}, block)
	case http.MethodGet, http.MethodPost:
		blocks, err := q.ListManagedWriteBlocks(ctx, id)
		if err != nil {
			return err
		}
		// Ignore any blocks appended after the session snapshot was loaded.
		if int64(len(blocks)) < session.NextSequence {
			return storage.ErrFileChanged
		}
		blocks = blocks[:session.NextSequence]
		if r.Method == http.MethodPost {
			commitSequence, err := strconv.ParseInt(query.Get("sequence"), 10, 64)
			if err != nil || commitSequence != session.NextSequence {
				return storage.ErrFileChanged
			}
			query.Set("revision", session.BaseRevision)
			query.Set("commit", id+"-"+strconv.FormatInt(commitSequence, 10))
			r = r.Clone(ctx)
			r.URL.RawQuery = query.Encode()
			if session.PublishedRevision != "" {
				return json.NewEncoder(w).Encode(session.PublishedRevision)
			}
			var published string
			err = s.publishWithReceipt(r, drive, member, key, func(base database.ManagedFile, reserve func(bool) (string, error)) (string, int64, error) {
				reader := newSessionReader(ctx, s, base, blocks)
				revision, err := reserve(true)
				if err != nil {
					return "", 0, err
				}
				manifest, err := buildManifest(ctx, s.Contents, reader)
				if err != nil {
					return "", 0, err
				}
				return revision, reader.size, storeManifest(ctx, s.Contents, revision, manifest)
			}, func(q database.ManagedQueries, revision string) error {
				err := q.MarkManagedWriteSessionPublished(ctx, id, commitSequence, revision)
				if errors.Is(err, sql.ErrNoRows) {
					return storage.ErrFileChanged
				}
				published = revision
				return err
			})
			if err != nil {
				return err
			}
			if published == "" {
				current, err := q.GetManagedWriteSession(ctx, dbsql.GetManagedWriteSessionParams{ID: id, Drive: drive, Member: member})
				if err != nil {
					return err
				}
				published = current.PublishedRevision
				if published == "" {
					return storage.ErrFileChanged
				}
			}
			return json.NewEncoder(w).Encode(published)
		}
		base, _, err := s.writeBase(ctx, drive, member, key, session.BaseRevision, "", false)
		if err != nil {
			return err
		}
		reader := newSessionReader(ctx, s, base, blocks)
		offset, offsetErr := strconv.ParseInt(query.Get("offset"), 10, 64)
		size, sizeErr := strconv.ParseInt(query.Get("size"), 10, 64)
		if offsetErr != nil || sizeErr != nil || offset < 0 || size < 0 || size > writeSessionBlockLimit || offset > reader.size {
			return fs.ErrInvalid
		}
		reader.offset = offset
		data := make([]byte, min(size, reader.size-offset))
		if _, err := io.ReadFull(reader, data); err != nil {
			return err
		}
		_, err = w.Write(data)
		return err
	default:
		w.WriteHeader(http.StatusMethodNotAllowed)
		return nil
	}
}

type sessionReader struct {
	ctx          context.Context
	server       *Server
	base         database.ManagedFile
	blocks       []database.ManagedWriteBlock
	size, offset int64
}

func newSessionReader(ctx context.Context, server *Server, base database.ManagedFile, blocks []database.ManagedWriteBlock) *sessionReader {
	size := base.Size
	for _, block := range blocks {
		if block.ByteLength == 0 {
			size = block.ByteOffset
		} else {
			size = max(size, block.ByteOffset+block.ByteLength)
		}
	}
	return &sessionReader{ctx: ctx, server: server, base: base, blocks: blocks, size: size}
}

func (r *sessionReader) Read(data []byte) (int, error) {
	if r.offset >= r.size {
		return 0, io.EOF
	}
	data = data[:min(int64(len(data)), r.size-r.offset)]
	clear(data)
	end := r.offset + int64(len(data))
	if limit := min(end, r.base.Size); limit > r.offset {
		file := storage.FileInfo{Object: managedObject(r.base), Revision: r.base.Revision}
		if err := r.server.read(r.ctx, file, r.offset, data[:limit-r.offset]); err != nil {
			return 0, err
		}
	}
	for _, block := range r.blocks {
		start := max(r.offset, block.ByteOffset)
		if start >= end {
			continue
		}
		if block.ByteLength == 0 {
			clear(data[start-r.offset:])
			continue
		}
		limit := min(end, block.ByteOffset+block.ByteLength)
		if limit <= start {
			continue
		}
		if err := readObject(r.ctx, r.server.Contents, block.ObjectKey, start-block.ByteOffset, data[start-r.offset:limit-r.offset]); err != nil {
			return 0, err
		}
	}
	r.offset = end
	return len(data), nil
}

var _ io.Reader = (*sessionReader)(nil)
