package plugin

// MarkAllConfigDirty recreates existing containers on their next start. It is
// used after the saved plugin network settings change.
func (m *Manager) MarkAllConfigDirty() error {
	m.mu.Lock()
	now := m.now()
	for index := range m.state.Instances {
		m.state.Instances[index].ConfigDirty = true
		m.state.Instances[index].UpdatedAt = now
	}
	m.mu.Unlock()
	return m.persist()
}
