package networkmanager

import (
	"context"
	"fmt"

	"github.com/godbus/dbus/v5"
)

const (
	nmName           = "org.freedesktop.NetworkManager"
	nmPath           = dbus.ObjectPath("/org/freedesktop/NetworkManager")
	deviceIface      = "org.freedesktop.NetworkManager.Device"
	wirelessIface    = "org.freedesktop.NetworkManager.Device.Wireless"
	accessPointIFace = "org.freedesktop.NetworkManager.AccessPoint"
)

type Checker struct{}

func New() Checker {
	return Checker{}
}

func (Checker) CurrentSSID(ctx context.Context, iface string) (string, bool, error) {
	conn, err := dbus.SystemBusPrivate(dbus.WithContext(ctx))
	if err != nil {
		return "", false, err
	}
	defer conn.Close()
	if err := conn.Auth(nil); err != nil {
		return "", false, err
	}
	if err := conn.Hello(); err != nil {
		return "", false, err
	}

	manager := conn.Object(nmName, nmPath)
	var devicePath dbus.ObjectPath
	if call := manager.CallWithContext(ctx, nmName+".GetDeviceByIpIface", 0, iface); call.Err != nil {
		return "", false, call.Err
	} else if err := call.Store(&devicePath); err != nil {
		return "", false, err
	}

	device := conn.Object(nmName, devicePath)
	activeAP, err := objectPathProperty(device, wirelessIface+".ActiveAccessPoint")
	if err != nil {
		return "", false, err
	}
	if activeAP == "/" {
		return "", false, nil
	}

	ap := conn.Object(nmName, activeAP)
	variant, err := ap.GetProperty(accessPointIFace + ".Ssid")
	if err != nil {
		return "", false, err
	}
	switch value := variant.Value().(type) {
	case []byte:
		if len(value) == 0 {
			return "", false, nil
		}
		return string(value), true, nil
	case string:
		if value == "" {
			return "", false, nil
		}
		return value, true, nil
	default:
		return "", false, fmt.Errorf("unexpected SSID property type %T", value)
	}
}

func objectPathProperty(obj dbus.BusObject, name string) (dbus.ObjectPath, error) {
	variant, err := obj.GetProperty(name)
	if err != nil {
		return "/", err
	}
	path, ok := variant.Value().(dbus.ObjectPath)
	if !ok {
		return "/", fmt.Errorf("unexpected object path property type %T", variant.Value())
	}
	return path, nil
}
