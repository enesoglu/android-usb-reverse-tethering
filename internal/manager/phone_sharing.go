package manager

import (
	"context"
	"errors"
	"time"
)

// phoneSharing preserves enough state to restore the previous USB function
// and keeps reverse auto-connect paused across USB re-enumeration and restarts.
type phoneSharing struct {
	Serial          string `json:"serial"`
	RestoreFunction string `json:"restoreFunction"`
}

const (
	checkingPhoneShare    = "Checking the phone's USB sharing mode"
	reconnectSharingPhone = "Reconnect the same phone over USB to change sharing mode"
)

func usbFunctionApplied(state, function string) bool {
	if function == "" {
		return state == "adb"
	}
	return state == function+",adb" || state == "adb,"+function
}

func restoreUSBFunction(state string) (string, bool) {
	for _, function := range []string{"", "mtp", "ptp", "midi"} {
		if usbFunctionApplied(state, function) {
			return function, true
		}
	}
	return "", false
}

func (m *Manager) UsePhoneInternet(serial string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.ctx == nil || m.ctx.Err() != nil || m.closed {
		return errors.New("device manager is unavailable")
	}
	if m.phoneSwitching || m.config.PhoneSharing != nil {
		return errors.New("a USB sharing mode is already selected")
	}
	if m.active != nil && m.active.device.Serial != serial {
		return errors.New("select the phone currently connected to USB Relay")
	}
	for _, device := range m.devices {
		if device.Serial == serial && device.State == "device" && m.trust(serial).Pin != "" {
			m.phoneSwitching = true
			m.shutdown.Add(1)
			go m.startPhoneSharing(serial)
			return nil
		}
	}
	return errors.New("connect a paired phone over USB first")
}

func (m *Manager) startPhoneSharing(serial string) {
	defer m.finishPhoneSwitch()
	state, err := m.backend.USBState(m.ctx, serial)
	restore, supported := restoreUSBFunction(state)
	m.mu.Lock()
	if err != nil || !supported {
		m.message = "USB sharing cannot start in the phone's current USB mode. Connect the paired phone directly over USB."
		m.mu.Unlock()
		return
	}
	sharing := &phoneSharing{Serial: serial, RestoreFunction: restore}
	next := m.config
	next.PhoneSharing = sharing
	if err := m.save(next); err != nil {
		m.message = "Could not save the previous USB mode"
		m.mu.Unlock()
		return
	}
	m.config = next
	m.resumeSerial = ""
	m.state = "switching"
	m.message = "Switching Windows to the phone's USB connection"
	active := m.active
	if active != nil {
		active.cancel()
	}
	m.mu.Unlock()
	if active != nil {
		select {
		case <-active.done:
		case <-m.ctx.Done():
			return
		}
	}

	ctx, cancel := context.WithTimeout(m.ctx, 12*time.Second)
	changeUSBFunction(ctx, m.backend, serial, "rndis")
	enabled := waitUSBFunction(ctx, m.backend, serial, "rndis")
	cancel()
	if !enabled {
		if m.restorePhoneUSB(sharing) {
			m.endPhoneSharing(sharing, active != nil, "This phone could not start USB sharing")
		} else {
			m.setPhoneSharingStatus("Reconnect the phone or turn off USB tethering on Android, then choose Use PC internet")
		}
		return
	}

	ctx, cancel = context.WithTimeout(m.ctx, 8*time.Second)
	internet, otherRoute := m.backend.TetherInternet(ctx, serial)
	cancel()
	if internet && otherRoute {
		m.setPhoneSharingStatus("The phone's internet works over USB. Windows still prefers another connection. Disconnect it in Windows to use the phone.")
	} else if internet {
		m.setPhoneSharingStatus("Internet verified through the phone's USB connection")
	} else {
		m.setPhoneSharingStatus("USB sharing is on. Windows could not verify internet through the phone. Check its data connection.")
	}
}

func (m *Manager) UsePCInternet() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.ctx == nil || m.ctx.Err() != nil || m.closed {
		return errors.New("device manager is unavailable")
	}
	if m.phoneSwitching || m.config.PhoneSharing == nil {
		return errors.New("there is no phone sharing session ready to stop")
	}
	m.phoneSwitching = true
	m.state = "switching"
	m.message = "Restoring the phone's previous USB mode"
	sharing := m.config.PhoneSharing
	m.shutdown.Add(1)
	go func() {
		defer m.finishPhoneSwitch()
		if !m.restorePhoneUSB(sharing) {
			m.setPhoneSharingStatus("Reconnect the same phone over USB, then try Use PC internet again")
			return
		}
		m.endPhoneSharing(sharing, true, "Connecting the phone to this computer")
	}()
	return nil
}

func (m *Manager) restorePhoneUSB(sharing *phoneSharing) bool {
	ctx, cancel := context.WithTimeout(m.ctx, 12*time.Second)
	defer cancel()
	state, err := m.backend.USBState(ctx, sharing.Serial)
	if err == nil && usbFunctionApplied(state, sharing.RestoreFunction) {
		return true
	}
	// Re-enumeration can hide ADB briefly. Wait for the same phone before
	// asking it to switch back, and never change another USB device.
	if err != nil {
		reconnect, stop := context.WithTimeout(ctx, 5*time.Second)
		ready := waitUSBFunction(reconnect, m.backend, sharing.Serial, "rndis")
		stop()
		if !ready {
			state, err = m.backend.USBState(ctx, sharing.Serial)
			return err == nil && usbFunctionApplied(state, sharing.RestoreFunction)
		}
	}
	if err == nil && !usbFunctionApplied(state, "rndis") {
		return false
	}
	changeUSBFunction(ctx, m.backend, sharing.Serial, sharing.RestoreFunction)
	return waitUSBFunction(ctx, m.backend, sharing.Serial, sharing.RestoreFunction)
}

func changeUSBFunction(ctx context.Context, backend Backend, serial, function string) {
	request, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	// ADB may report a transport error for a successful USB mode change.
	_ = backend.SetUSBFunction(request, serial, function)
}

func waitUSBFunction(ctx context.Context, backend Backend, serial, function string) bool {
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()
	for ctx.Err() == nil {
		if state, err := backend.USBState(ctx, serial); err == nil && usbFunctionApplied(state, function) {
			return true
		}
		select {
		case <-ctx.Done():
			return false
		case <-ticker.C:
		}
	}
	return false
}

func (m *Manager) setPhoneSharingStatus(message string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.state = "phone_sharing"
	m.message = message
}

func (m *Manager) finishPhoneSwitch() {
	m.mu.Lock()
	m.phoneSwitching = false
	m.mu.Unlock()
	m.shutdown.Done()
}

func (m *Manager) endPhoneSharing(sharing *phoneSharing, resume bool, message string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.clearPhoneSharingLocked(sharing, resume, message)
}

func (m *Manager) clearPhoneSharingLocked(sharing *phoneSharing, resume bool, message string) bool {
	next := m.config
	next.PhoneSharing = nil
	if err := m.save(next); err != nil {
		m.state = "phone_sharing"
		m.message = "USB mode was restored, but the change could not be saved. Try Use PC internet again."
		return false
	}
	m.config = next
	m.state = "disconnected"
	m.message = message
	if resume {
		m.resumeSerial = sharing.Serial
		m.resumeUntil = time.Now().Add(30 * time.Second)
		delete(m.suppressed, sharing.Serial)
		delete(m.retry, sharing.Serial)
	}
	return true
}

// Called with m.mu held. The ADB check runs without it, so recheck ownership
// before clearing a marker after an unplug or manual change on Android.
func (m *Manager) phoneSharingBlocksReverse(ctx context.Context, ready map[string]bool) bool {
	if m.phoneSwitching {
		return true
	}
	sharing := m.config.PhoneSharing
	if sharing == nil {
		return false
	}
	if !ready[sharing.Serial] {
		m.state = "phone_sharing"
		m.message = reconnectSharingPhone
		return true
	}
	m.mu.Unlock()
	state, err := m.backend.USBState(ctx, sharing.Serial)
	m.mu.Lock()
	if m.phoneSwitching || m.config.PhoneSharing != sharing {
		return m.phoneSwitching || m.config.PhoneSharing != nil
	}
	if err != nil {
		return true
	}
	if _, restorable := restoreUSBFunction(state); restorable {
		return !m.clearPhoneSharingLocked(sharing, false, "USB sharing ended")
	}
	if usbFunctionApplied(state, "rndis") && (m.message == checkingPhoneShare || m.message == reconnectSharingPhone) {
		m.message = "The phone is sharing its connection over USB"
	}
	return true
}
