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
	deviceTypeWiFi   = uint32(2)
)

type Checker struct{}

func New() Checker {
	return Checker{}
}

func (Checker) CurrentSSID(ctx context.Context, iface string) (string, bool, error) {
	conn, err := systemBus(ctx)
	if err != nil {
		return "", false, err
	}
	defer conn.Close()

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

func (Checker) WiFiInterfaces(ctx context.Context) ([]string, error) {
	conn, err := systemBus(ctx)
	if err != nil {
		return nil, err
	}
	defer conn.Close()

	manager := conn.Object(nmName, nmPath)
	var paths []dbus.ObjectPath
	if call := manager.CallWithContext(ctx, nmName+".GetDevices", 0); call.Err != nil {
		return nil, call.Err
	} else if err := call.Store(&paths); err != nil {
		return nil, err
	}
	var interfaces []string
	for _, path := range paths {
		device := conn.Object(nmName, path)
		deviceType, err := uint32Property(device, deviceIface+".DeviceType")
		if err != nil || deviceType != deviceTypeWiFi {
			continue
		}
		name, err := stringProperty(device, deviceIface+".Interface")
		if err != nil || name == "" {
			continue
		}
		interfaces = append(interfaces, name)
	}
	return interfaces, nil
}

func systemBus(ctx context.Context) (*dbus.Conn, error) {
	conn, err := dbus.SystemBusPrivate(dbus.WithContext(ctx))
	if err != nil {
		return nil, err
	}
	if err := conn.Auth(nil); err != nil {
		conn.Close()
		return nil, err
	}
	if err := conn.Hello(); err != nil {
		conn.Close()
		return nil, err
	}
	return conn, nil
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

func stringProperty(obj dbus.BusObject, name string) (string, error) {
	variant, err := obj.GetProperty(name)
	if err != nil {
		return "", err
	}
	value, ok := variant.Value().(string)
	if !ok {
		return "", fmt.Errorf("unexpected string property type %T", variant.Value())
	}
	return value, nil
}

func uint32Property(obj dbus.BusObject, name string) (uint32, error) {
	variant, err := obj.GetProperty(name)
	if err != nil {
		return 0, err
	}
	value, ok := variant.Value().(uint32)
	if !ok {
		return 0, fmt.Errorf("unexpected uint32 property type %T", variant.Value())
	}
	return value, nil
}
