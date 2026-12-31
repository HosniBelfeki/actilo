//go:build linux

package driver

import "github.com/godbus/dbus/v5"

// sessionBus connects to the session bus, and never starts one: a server
// without a desktop has none, and a new empty bus would be of no use.
func sessionBus() (*dbus.Conn, error) {
	conn, err := dbus.SessionBusPrivateNoAutoStartup()
	if err != nil {
		return nil, err
	}
	if err = conn.Auth(nil); err == nil {
		err = conn.Hello()
	}
	if err != nil {
		_ = conn.Close()
		return nil, err
	}
	return conn, nil
}
