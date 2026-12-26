package strmscrape

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"
)

type scrapeWrites map[string]string

func (w scrapeWrites) write(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		return err
	}
	if w != nil {
		sum := sha256.Sum256(data)
		w[path] = hex.EncodeToString(sum[:])
	}
	return nil
}

func fileDigest(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// 登记和作品索引共用任务库，但重建展示索引不能推断或重建文件归属。
type artifactRepository struct {
	dbPath string
	work   workGroup
}

func (s *Service) artifacts(g workGroup) artifactRepository {
	return artifactRepository{s.indexPath(g.taskID), g}
}

func (r artifactRepository) update(ctx context.Context, changes scrapeWrites) error {
	if len(changes) == 0 || r.work.taskID == 0 {
		return nil
	}
	db, err := openTaskIndexDB(r.dbPath)
	if err != nil {
		return err
	}
	defer db.Close()
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	for path, digest := range changes {
		rel, err := filepath.Rel(r.work.absDir, path)
		if err != nil {
			return err
		}
		if digest == "" {
			_, err = tx.ExecContext(ctx, `DELETE FROM scrape_artifacts WHERE work_key=? AND path=?`, r.work.relKey, rel)
		} else {
			_, err = tx.ExecContext(ctx, `INSERT OR REPLACE INTO scrape_artifacts(work_key,path,digest) VALUES(?,?,?)`, r.work.relKey, rel, digest)
		}
		if err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (r artifactRepository) list(ctx context.Context) (scrapeWrites, error) {
	if r.work.taskID == 0 {
		return nil, nil
	}
	if _, err := os.Stat(r.dbPath); os.IsNotExist(err) {
		return nil, nil
	} else if err != nil {
		return nil, err
	}
	db, err := openTaskIndexDB(r.dbPath)
	if err != nil {
		return nil, err
	}
	defer db.Close()
	rows, err := db.QueryContext(ctx, `SELECT path,digest FROM scrape_artifacts WHERE work_key=?`, r.work.relKey)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := scrapeWrites{}
	for rows.Next() {
		var path, digest string
		if err := rows.Scan(&path, &digest); err != nil {
			return nil, err
		}
		out[filepath.Join(r.work.absDir, path)] = digest
	}
	return out, rows.Err()
}
