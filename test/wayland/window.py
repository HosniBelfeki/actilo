"""A full-screen window that writes down what happens to it, one line each."""
import sys

import gi

gi.require_version("Gdk", "3.0")
gi.require_version("Gtk", "3.0")
from gi.repository import Gdk, Gtk  # noqa: E402

log = open(sys.argv[1], "a", encoding="utf-8", buffering=1)


def note(*words):
    print(*words, file=log)


window = Gtk.Window(title="Actilo test window")
window.connect("destroy", Gtk.main_quit)
box = Gtk.Box(orientation=Gtk.Orientation.VERTICAL, spacing=40, margin=80)
window.add(box)

for name in ("Send", "Delete account"):
    button = Gtk.Button(label=name)
    button.connect("clicked", lambda _, name=name: note("clicked", name))
    box.pack_start(button, False, False, 0)

entry = Gtk.Entry()
entry.get_accessible().set_name("Message")
entry.connect("changed", lambda e: note("text", e.get_text()))
entry.connect("activate", lambda e: note("sent", e.get_text()))
box.pack_start(entry, False, False, 0)

area = Gtk.EventBox()
area.add(Gtk.Label(label="An area that sees the mouse"))
area.add_events(
    Gdk.EventMask.BUTTON_PRESS_MASK | Gdk.EventMask.BUTTON_RELEASE_MASK
    | Gdk.EventMask.SCROLL_MASK | Gdk.EventMask.SMOOTH_SCROLL_MASK
)
area.connect("button-press-event", lambda _, e: note("down", e.button, round(e.x_root), round(e.y_root)))
area.connect("button-release-event", lambda _, e: note("up", e.button, round(e.x_root), round(e.y_root)))


def scrolled(_, event):
    ok, _, dy = event.get_scroll_deltas()
    if not ok:
        dy = {Gdk.ScrollDirection.UP: -1, Gdk.ScrollDirection.DOWN: 1}.get(event.direction, 0)
    if dy:
        note("scroll", "down" if dy > 0 else "up")


area.connect("scroll-event", scrolled)
box.pack_start(area, True, True, 0)

window.fullscreen()
window.show_all()
window.connect("notify::is-active", lambda w, _: note("active", w.is_active()))
Gtk.main()
