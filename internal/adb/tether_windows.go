package adb

import (
	"context"
	"errors"
	"math/bits"
	"net"
	"net/http"
	"net/http/httptrace"
	"strings"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

func (c *Client) tetherCommand(ctx context.Context, serial string, args ...string) (string, error) {
	exe := c.adbPath()
	usb, err := runADB(ctx, exe, "", "-d", "get-serialno")
	if err != nil || !validSerial.MatchString(serial) || strings.TrimSpace(usb) != serial {
		return "", errors.New("connect the selected phone directly over USB")
	}
	return runADB(ctx, exe, "", append([]string{"-s", serial}, args...)...)
}

// USBState reads the USB configuration actually applied by the device.
func (c *Client) USBState(ctx context.Context, serial string) (string, error) {
	query, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	raw, err := c.tetherCommand(query, serial, "shell", "getprop", "sys.usb.state")
	return strings.TrimSpace(raw), err
}

// SetUSBFunction requests a USB mode change. The transport can close before ADB
// returns an exit code, so the caller must check the resulting mode.
func (c *Client) SetUSBFunction(ctx context.Context, serial, function string) error {
	args := []string{"shell", "svc", "usb", "setFunctions"}
	switch function {
	case "":
	case "rndis", "mtp", "ptp", "midi":
		args = append(args, function)
	default:
		return errors.New("unsupported Android USB function")
	}
	_, err := c.tetherCommand(ctx, serial, args...)
	return err
}

func (c *Client) TetherInternet(ctx context.Context, serial string) (online, otherRoute bool) {
	ticker := time.NewTicker(300 * time.Millisecond)
	defer ticker.Stop()
	for ctx.Err() == nil {
		output, err := c.tetherCommand(ctx, serial, "shell", "ip", "-4", "-o", "addr", "show")
		if err == nil {
			gateways := make(map[string]bool)
			for _, line := range strings.Split(output, "\n") {
				fields := strings.Fields(line)
				if len(fields) < 4 || fields[2] != "inet" {
					continue
				}
				name := fields[1]
				if !strings.HasPrefix(name, "rndis") && !strings.HasPrefix(name, "usb") {
					continue
				}
				if ip, _, err := net.ParseCIDR(fields[3]); err == nil {
					gateways[ip.String()] = true
				}
			}
			if index, address := tetherAdapter(gateways); index != 0 {
				return checkTetherInternet(ctx, index, address)
			}
		}
		select {
		case <-ctx.Done():
			return false, false
		case <-ticker.C:
		}
	}
	return false, false
}

func tetherAdapter(gateways map[string]bool) (uint32, net.IP) {
	if len(gateways) == 0 {
		return 0, nil
	}
	size := uint32(15 * 1024)
	for attempts := 0; attempts < 3 && size <= 1024*1024; attempts++ {
		buffer := make([]byte, size)
		head := (*windows.IpAdapterAddresses)(unsafe.Pointer(&buffer[0]))
		err := windows.GetAdaptersAddresses(windows.AF_INET, windows.GAA_FLAG_INCLUDE_GATEWAYS, 0, head, &size)
		if errors.Is(err, windows.ERROR_BUFFER_OVERFLOW) {
			continue
		}
		if err != nil {
			return 0, nil
		}
		for adapter := head; adapter != nil; adapter = adapter.Next {
			if adapter.OperStatus != windows.IfOperStatusUp || adapter.IfType != windows.IF_TYPE_ETHERNET_CSMACD {
				continue
			}
			for gateway := adapter.FirstGatewayAddress; gateway != nil; gateway = gateway.Next {
				if !gateways[gateway.Address.IP().String()] {
					continue
				}
				for address := adapter.FirstUnicastAddress; address != nil; address = address.Next {
					ip := address.Address.IP().To4()
					if ip != nil && ip.IsGlobalUnicast() {
						return adapter.IfIndex, append(net.IP(nil), ip...)
					}
				}
			}
		}
		break
	}
	return 0, nil
}

func checkTetherInternet(ctx context.Context, index uint32, address net.IP) (online, otherRoute bool) {
	// Winsock takes the interface index for IP_UNICAST_IF in network byte order.
	const ipUnicastIf = 31
	dialer := net.Dialer{LocalAddr: &net.TCPAddr{IP: address}, Control: func(_, _ string, socket syscall.RawConn) error {
		var setErr error
		if err := socket.Control(func(fd uintptr) {
			setErr = windows.SetsockoptInt(windows.Handle(fd), windows.IPPROTO_IP, ipUnicastIf, int(bits.ReverseBytes32(index)))
		}); err != nil {
			return err
		}
		return setErr
	}}
	transport := &http.Transport{
		DisableKeepAlives: true,
		DialContext: func(ctx context.Context, _, address string) (net.Conn, error) {
			return dialer.DialContext(ctx, "tcp4", address)
		},
	}
	var alternativeRoute atomic.Bool
	trace := &httptrace.ClientTrace{GotConn: func(info httptrace.GotConnInfo) {
		if peer, ok := info.Conn.RemoteAddr().(*net.TCPAddr); ok {
			var destination windows.SockaddrInet4
			copy(destination.Addr[:], peer.IP.To4())
			var best uint32
			alternativeRoute.Store(windows.GetBestInterfaceEx(&destination, &best) == nil && best != index)
		}
	}}
	request, err := http.NewRequestWithContext(httptrace.WithClientTrace(ctx, trace), http.MethodGet, "https://connectivitycheck.gstatic.com/generate_204", nil)
	if err != nil {
		return false, false
	}
	request.Header.Set("User-Agent", "")
	response, err := transport.RoundTrip(request)
	if err != nil {
		return false, false
	}
	response.Body.Close()
	return response.StatusCode == http.StatusNoContent, alternativeRoute.Load()
}
