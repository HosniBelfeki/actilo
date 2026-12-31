"""Answers the dialog of GNOME or KDE the way a user does who allows control.

It presses the switches and then the Share or Approve button through the accessibility
tree, writes what the dialog held, and counts how often it was shown.
"""
import sys
import time

import gi

gi.require_version("Atspi", "2.0")
from gi.repository import Atspi, GLib  # noqa: E402

log = open(sys.argv[1], "a", encoding="utf-8", buffering=1)


def walk(node, depth=0):
    if node is None or depth > 40:
        return
    yield node, depth
    for i in range(node.get_child_count()):
        yield from walk(node.get_child_at_index(i), depth + 1)


def has(node, state):
    return node.get_state_set().contains(state)


def press(node):
    action = node.get_action_iface()
    return bool(action and action.get_n_actions() and action.do_action(0))


def answer(app):
    nodes = [(n, d) for n, d in walk(app)]
    share = [n for n, _ in nodes if n.get_name().replace("&", "") in ("Share", "Approve") and "button" in n.get_role_name()]
    if not share or not has(share[0], Atspi.StateType.SHOWING):
        return False
    print("--- dialog", file=log)
    for n, d in nodes:
        states = [s for s in ("CHECKED", "PRESSED", "SELECTED", "SENSITIVE", "SHOWING", "CHECKABLE") if has(n, getattr(Atspi.StateType, s))]
        action = n.get_action_iface()
        names = [action.get_action_name(i) for i in range(action.get_n_actions())] if action else []
        print("  " * d, n.get_role_name(), repr(n.get_name()), states, names, file=log)
    for n, _ in nodes:
        # The only monitor is chosen already, and pressing it would undo that.
        if n.get_role_name() in ("switch", "check box") and not has(n, Atspi.StateType.CHECKED):
            print("press", n.get_role_name(), repr(n.get_name()), press(n), file=log)
            time.sleep(0.5)
    for _ in range(20):
        if has(share[0], Atspi.StateType.SENSITIVE):
            break
        time.sleep(0.2)
    for n, _ in nodes:
        if n.get_role_name() in ("switch", "check box", "toggle button"):
            print("now", repr(n.get_name()), has(n, Atspi.StateType.CHECKED), has(n, Atspi.StateType.PRESSED), file=log)
    print("press", share[0].get_name(), press(share[0]), file=log)
    return True


while True:
    try:
        desktop = Atspi.get_desktop(0)
        for i in range(desktop.get_child_count()):
            app = desktop.get_child_at_index(i)
            if app and "portal" in (app.get_name() or "") and answer(app):
                time.sleep(2)
    except GLib.Error as err:
        print("retry:", err.message, file=log)
    time.sleep(0.5)
