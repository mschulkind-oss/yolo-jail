package config

import (
	"sync"

	"github.com/mschulkind-oss/yolo-jail/internal/packload"
)

// validationMemo caches pack- and loophole-resolution queries within a single
// validateConfigWithEditContext call (edit == nil) and pre-warms them concurrently.
// Each query runs at most once per validation pass instead of once per validator.
type validationMemo struct {
	workspace string
	resolver  LoopholeResolver
	wg        sync.WaitGroup

	knownOnce sync.Once
	knownMap  map[string]LoopholeInfo
	knownOK   bool

	selectedOnce       sync.Once
	selectedResolution PackSelection
	selectedErr        error

	wsSelectedOnce  sync.Once
	wsSelectedPacks []*packload.Pack
	wsFiles         map[string]string
	wsComplete      bool

	profileCLIsOnce sync.Once
	profileCLIs     []string
	profileCapable  map[string]bool
	profileCLIsOK   bool
}

func newValidationMemo(workspace string, resolver LoopholeResolver) *validationMemo {
	return &validationMemo{
		workspace: workspace,
		resolver:  resolver,
	}
}

func (m *validationMemo) warm() {
	if m.resolver != nil {
		m.wg.Add(1)
		go func() {
			defer m.wg.Done()
			m.known()
		}()
	}
	m.wg.Add(3)
	go func() {
		defer m.wg.Done()
		m.selected()
	}()
	go func() {
		defer m.wg.Done()
		m.wsSelected()
	}()
	go func() {
		defer m.wg.Done()
		m.profileCLIsQuery()
	}()
}

func (m *validationMemo) wait() {
	m.wg.Wait()
}

func (m *validationMemo) known() (map[string]LoopholeInfo, bool) {
	m.knownOnce.Do(func() {
		if m.resolver != nil {
			m.knownMap, m.knownOK = m.resolver.Known()
		}
	})
	return m.knownMap, m.knownOK
}

func (m *validationMemo) selected() ([]*packload.Pack, bool) {
	resolution, err := m.selectedDetailed()
	return resolution.Packs(), err == nil && resolution.Complete()
}

func (m *validationMemo) selectedDetailed() (PackSelection, error) {
	m.selectedOnce.Do(func() {
		m.selectedResolution, _, m.selectedErr = UserScopeSelectedPackResolution()
	})
	return m.selectedResolution, m.selectedErr
}

func (m *validationMemo) wsSelected() ([]*packload.Pack, map[string]string, bool) {
	m.wsSelectedOnce.Do(func() {
		m.wsSelectedPacks, m.wsFiles, m.wsComplete = resolveSelectedPacksForWorkspace(m.workspace)
	})
	return m.wsSelectedPacks, m.wsFiles, m.wsComplete
}

func (m *validationMemo) profileCLIsQuery() ([]string, map[string]bool, bool) {
	m.profileCLIsOnce.Do(func() {
		m.profileCLIs, m.profileCapable, m.profileCLIsOK = ProfileCLINames()
	})
	return m.profileCLIs, m.profileCapable, m.profileCLIsOK
}

type memoLoopholeResolver struct {
	memo *validationMemo
}

func (r memoLoopholeResolver) Known() (map[string]LoopholeInfo, bool) {
	return r.memo.known()
}
