//go:build linux && !android

package main

import "github.com/ebitengine/purego"

// Optional native notifications for graphical sessions. A missing notification
// daemon or library must not prevent the inbox or the app itself from opening.
type gtkNotice struct {
	beep             func(uintptr)
	clearHints       func(uintptr)
	setHint          func(uintptr, string, uintptr)
	boolValue        func(int32) uintptr
	stringValue      func(string) uintptr
	tried            bool
	callback, object uintptr
	init             func(string) int32
	make             func(string, string, uintptr) uintptr
	update           func(uintptr, string, string, uintptr) int32
	action           func(uintptr, string, string, uintptr, uintptr, uintptr)
	show, close      func(uintptr, uintptr) int32
}

func (g *gtkUI) playNotice() {
	if g.notify.beep != nil {
		g.notify.beep(g.screen())
	}
}

func (g *gtkUI) alertNotice(silent bool) {
	n := &g.notify
	if !n.tried {
		n.tried = true
		lib, err := purego.Dlopen("libnotify.so.4", purego.RTLD_NOW|purego.RTLD_LOCAL)
		if err != nil {
			return
		}
		for k, f := range map[string]any{
			"notify_notification_clear_hints": &n.clearHints, "notify_notification_set_hint": &n.setHint,
			"g_variant_new_boolean": &n.boolValue, "g_variant_new_string": &n.stringValue,
			"notify_init": &n.init, "notify_notification_new": &n.make, "notify_notification_update": &n.update,
			"notify_notification_add_action": &n.action, "notify_notification_show": &n.show, "notify_notification_close": &n.close} {
			ptr, err := purego.Dlsym(lib, k)
			if err != nil {
				return
			}
			purego.RegisterFunc(f, ptr)
		}
		if n.init(tr("快猫")) == 0 {
			return
		}
		n.object = n.make(tr("快猫"), tr("消息已更新"), 0)
		if n.object == 0 {
			return
		}
		n.callback = purego.NewCallback(func(object, action, data uintptr) {
			if object == n.object && !g.w.closing {
				g.present(g.win)
				g.w.followAlert()
			}
		})
		n.action(n.object, "default", tr("消息中心"), n.callback, 0, 0)
	} else if n.object != 0 {
		n.update(n.object, tr("快猫"), tr("消息已更新"), 0)
	}
	if n.object != 0 {
		n.clearHints(n.object)
		if silent {
			n.setHint(n.object, "suppress-sound", n.boolValue(1))
		} else {
			n.setHint(n.object, "sound-name", n.stringValue("message-new-instant"))
		}
		n.show(n.object, 0)
	}
}
func (g *gtkUI) dropNotice() {
	n := &g.notify
	if n.object != 0 {
		obj := n.object
		n.object = 0
		n.close(obj, 0)
		g.unref(obj)
	}
}
