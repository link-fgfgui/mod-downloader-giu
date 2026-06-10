package events

import "sync"

type Handler func(payload any)

var bus = struct {
	sync.RWMutex
	nextID   uint64
	handlers map[string]map[uint64]Handler
}{
	handlers: make(map[string]map[uint64]Handler),
}

func On(name string, handler Handler) func() {
	if name == "" || handler == nil {
		return func() {}
	}

	bus.Lock()
	bus.nextID++
	id := bus.nextID
	if bus.handlers[name] == nil {
		bus.handlers[name] = make(map[uint64]Handler)
	}
	bus.handlers[name][id] = handler
	bus.Unlock()

	return func() {
		bus.Lock()
		defer bus.Unlock()
		if handlers := bus.handlers[name]; handlers != nil {
			delete(handlers, id)
			if len(handlers) == 0 {
				delete(bus.handlers, name)
			}
		}
	}
}

func Emit(name string, payload any) {
	bus.RLock()
	handlers := make([]Handler, 0, len(bus.handlers[name]))
	for _, handler := range bus.handlers[name] {
		handlers = append(handlers, handler)
	}
	bus.RUnlock()

	for _, handler := range handlers {
		handler(payload)
	}
}
