package client

import (
	"context"
)

func (m *Manager) Call(ctx context.Context, qualifiedName string, arguments map[string]any) (map[string]any, error) {
	prepared, err := m.PrepareCall(ctx, qualifiedName, arguments)
	if err != nil {
		return nil, err
	}
	return m.CallPrepared(ctx, prepared)
}

type toolCallObserver struct {
	call func(context.Context, string, func(context.Context) (map[string]any, error)) (map[string]any, error)
}

func (m *Manager) SetCallObserver(observer func(context.Context, string, func(context.Context) (map[string]any, error)) (map[string]any, error)) {
	if observer == nil {
		m.callObserver.Store(nil)
	} else {
		m.callObserver.Store(&toolCallObserver{call: observer})
	}
}
