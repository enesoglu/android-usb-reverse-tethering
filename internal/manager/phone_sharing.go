package manager

import (
	"context"
	"errors"
	"maps"
	"time"
)

// phoneSharing is the format used by settings that predate per-phone USB modes.
type phoneSharing struct {
	Serial          string `json:"serial"`
	RestoreFunction string `json:"restoreFunction"`
}

const checkingPhoneShare = "Checking this phone's USB sharing mode"

func (m *Manager) isSharing(serial string) bool {
	_, sharing := m.config.PhoneShares[serial]
	return sharing
}

func (m *Manager) readyForSharing(serial string) bool {
	for _, device := range m.devices {
		if device.Serial == serial && device.State == "device" {
			return true
		}
	}
	return false
}

func (m *Manager) savePhoneShareLocked(serial, restore string, sharing bool) error {
	next := m.config
	next.PhoneShares = make(map[string]string, len(m.config.PhoneShares)+1)
	maps.Copy(next.PhoneShares, m.config.PhoneShares)
	if sharing {
		next.PhoneShares[serial] = restore
	} else {
		delete(next.PhoneShares, serial)
	}
	if err := m.save(next); err != nil {
		return err
	}
	m.config = next
	return nil
}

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
	if m.phoneSwitching || m.isSharing(serial) {
		return errors.New("a USB sharing mode is already selected")
	}
	if m.active != nil && m.active.device.Serial != serial {
		return errors.New("select the phone currently connected to USB Relay")
	}
	if !m.readyForSharing(serial) || m.trust(serial).Pin == "" {
		return errors.New("connect a paired phone over USB first")
	}
	m.beginPhoneSharingLocked(serial)
	return nil
}

func (m *Manager) beginPhoneSharingLocked(serial string) {
	m.phoneSwitching = true
	m.phoneSwitchMessage = "Switching Windows to the phone's USB connection"
	m.shutdown.Add(1)
	go m.startPhoneSharing(serial)
}

func (m *Manager) startPhoneSharing(serial string) {
	defer m.finishPhoneSwitch()
	state, err := m.backend.USBState(m.ctx, serial)
	restore, supported := restoreUSBFunction(state)
	m.mu.Lock()
	if err != nil || !supported {
		message := "USB sharing cannot start in this phone's current USB mode. Connect the paired phone directly over USB."
		if m.isSharing(serial) {
			m.sharingMessages[serial] = message
		} else {
			m.message = message
		}
		m.mu.Unlock()
		return
	}
	if err := m.savePhoneShareLocked(serial, restore, true); err != nil {
		message := "Could not save the previous USB mode"
		if m.isSharing(serial) {
			m.sharingMessages[serial] = message
		} else {
			m.message = message
		}
		m.mu.Unlock()
		return
	}
	if m.resumeSerial == serial {
		m.resumeSerial = ""
	}
	active := m.active
	if active != nil && active.device.Serial == serial {
		active.cancel()
	} else {
		active = nil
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
		if m.restorePhoneUSB(serial, restore) {
			m.endPhoneSharing(serial, active != nil, "This phone could not start USB sharing")
		} else {
			m.setPhoneSharingStatus(serial, "Reconnect the phone or turn off USB tethering on Android, then choose Use PC internet")
		}
		return
	}

	ctx, cancel = context.WithTimeout(m.ctx, 8*time.Second)
	internet, otherRoute := m.backend.TetherInternet(ctx, serial)
	cancel()
	if internet && otherRoute {
		m.setPhoneSharingStatus(serial, "The phone's internet works over USB. Windows still prefers another connection. Disconnect it in Windows to use the phone.")
	} else if internet {
		m.setPhoneSharingStatus(serial, "Internet verified through the phone's USB connection")
	} else {
		m.setPhoneSharingStatus(serial, "USB sharing is on. Windows could not verify internet through the phone. Check its data connection.")
	}
}

func (m *Manager) UsePCInternet(serial string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.ctx == nil || m.ctx.Err() != nil || m.closed {
		return errors.New("device manager is unavailable")
	}
	restore, sharing := m.config.PhoneShares[serial]
	if m.phoneSwitching || !sharing || !m.readyForSharing(serial) {
		return errors.New("select a connected phone that is sharing its internet")
	}
	m.phoneSwitching = true
	m.phoneSwitchMessage = "Restoring the phone's previous USB mode"
	m.shutdown.Add(1)
	go func() {
		defer m.finishPhoneSwitch()
		if !m.restorePhoneUSB(serial, restore) {
			m.setPhoneSharingStatus(serial, "Reconnect this phone over USB, then try Use PC internet again")
			return
		}
		m.endPhoneSharing(serial, true, "Connecting the phone to this computer")
	}()
	return nil
}

func (m *Manager) restorePhoneUSB(serial, restore string) bool {
	ctx, cancel := context.WithTimeout(m.ctx, 12*time.Second)
	defer cancel()
	state, err := m.backend.USBState(ctx, serial)
	if err != nil {
		reconnect, stop := context.WithTimeout(ctx, 5*time.Second)
		ready := waitUSBFunction(reconnect, m.backend, serial, "rndis")
		stop()
		if ready {
			state, err = "rndis,adb", nil
		} else {
			state, err = m.backend.USBState(ctx, serial)
		}
	}
	if err != nil {
		return false
	}
	if _, restored := restoreUSBFunction(state); restored {
		return true
	}
	if !usbFunctionApplied(state, "rndis") {
		return false
	}
	changeUSBFunction(ctx, m.backend, serial, restore)
	return waitUSBFunction(ctx, m.backend, serial, restore)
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

func (m *Manager) setPhoneSharingStatus(serial, message string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.sharingMessages[serial] = message
}

func (m *Manager) finishPhoneSwitch() {
	m.mu.Lock()
	m.phoneSwitching = false
	m.mu.Unlock()
	m.shutdown.Done()
}

func (m *Manager) endPhoneSharing(serial string, resume bool, message string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.clearPhoneSharingLocked(serial, resume, message)
}

func (m *Manager) clearPhoneSharingLocked(serial string, resume bool, message string) {
	if err := m.savePhoneShareLocked(serial, "", false); err != nil {
		m.sharingMessages[serial] = "USB mode was restored, but the change could not be saved. Try Use PC internet again."
		return
	}
	delete(m.sharingMessages, serial)
	if m.active != nil {
		return
	}
	m.state = "disconnected"
	m.message = message
	if resume {
		m.resumeSerial = serial
		m.resumeUntil = time.Now().Add(30 * time.Second)
		delete(m.suppressed, serial)
		delete(m.retry, serial)
	}
}

// A saved mode only applies while its own phone is attached. A phone that was
// sharing can return with Android's default USB function after being unplugged.
func (m *Manager) reconcilePhoneSharing(ctx context.Context, ready map[string]bool) {
	for serial := range m.sharingMessages {
		if !ready[serial] && !m.phoneSwitching {
			delete(m.sharingMessages, serial)
		}
	}
	for serial, restore := range m.config.PhoneShares {
		if m.phoneSwitching || !ready[serial] {
			continue
		}
		message := m.sharingMessages[serial]
		m.mu.Unlock()
		state, err := m.backend.USBState(ctx, serial)
		m.mu.Lock()
		current, saved := m.config.PhoneShares[serial]
		if err != nil || m.phoneSwitching || !saved || current != restore || m.sharingMessages[serial] != message {
			continue
		}
		if usbFunctionApplied(state, "rndis") && message == "" {
			m.sharingMessages[serial] = "This phone is sharing its connection over USB"
		}
		if _, restorable := restoreUSBFunction(state); restorable {
			if message != "" {
				// Android ended sharing while the same phone remained attached.
				m.clearPhoneSharingLocked(serial, false, "USB sharing ended")
			} else if m.trust(serial).Pin != "" {
				m.beginPhoneSharingLocked(serial)
			}
		}
	}
}
