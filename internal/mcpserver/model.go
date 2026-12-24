package mcpserver

import (
	"context"
	"database/sql"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/zippy1981/ucrecords-go/internal/embed"
	"github.com/zippy1981/ucrecords-go/internal/store"
)

// modelFetch is the state of the background download of the helper's model file.
type modelFetch struct {
	mu         sync.Mutex
	running    bool
	progress   string
	finishedAt time.Time
	err        error
}

func (m *modelFetch) Write(b []byte) (int, error) {
	if line := strings.TrimSpace(string(b)); line != "" {
		m.mu.Lock()
		m.progress = line
		m.mu.Unlock()
	}
	return len(b), nil
}

// fetchModel is called when nothing can embed a question for model. If the helper lacks only its
// model file, it starts the download in the background and says how far it is. It returns "" when
// there is nothing to fetch: no helper, fetching is off, or a database with no vectors to compare
// a question with, for which the download would be of no use.
func (s *service) fetchModel(db *sql.DB, model string) string {
	if s.cfg.ModelSource.URL == "" || !s.cfg.Embed.ModelMissing(model) || !store.HasVectors(db, model) {
		return ""
	}
	m := &s.modelFetch
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.running {
		if m.err != nil && time.Since(m.finishedAt) < fetchRetryWait {
			return fmt.Sprintf("%v (`ucr model` in a terminal tries again)", m.err)
		}
		m.running, m.progress = true, "starting"
		go func() {
			_, err := embed.FetchModel(context.Background(), s.cfg.ModelSource, s.cfg.Embed.ModelFile,
				s.cfg.UserAgent, io.MultiWriter(os.Stderr, m))
			m.mu.Lock()
			defer m.mu.Unlock()
			m.running, m.err, m.finishedAt = false, err, time.Now()
		}()
	}
	return fmt.Sprintf("the embedding model is downloading in the background (%s); "+
		"hybrid search works once it is there", m.progress)
}
