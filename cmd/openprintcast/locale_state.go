package main

import "sync/atomic"

// localeState snapshots the displayed locale for work outside the UI loop.
type localeState struct {
	value atomic.Value
}

func newLocaleState(locale string) *localeState {
	state := &localeState{}
	state.Set(locale)
	return state
}

func (s *localeState) Set(locale string) {
	if locale == "" {
		locale = "en"
	}
	s.value.Store(locale)
}

func (s *localeState) Locale() string {
	value := s.value.Load()
	if value == nil {
		return "en"
	}
	return value.(string)
}

func (a *bridgeApp) currentLocale() string {
	if a.locale == nil {
		return "en"
	}
	return a.locale.Locale()
}
