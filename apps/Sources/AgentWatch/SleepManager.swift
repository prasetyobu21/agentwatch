import AppKit
import CoreBluetooth
import IOBluetooth
import IOKit
import IOKit.ps
import SwiftUI

@_silgen_name("IOBluetoothPreferenceSetControllerPowerState")
private func setBluetoothPowerState(_ state: Int32)

final class SleepManager: NSObject, ObservableObject, CBCentralManagerDelegate {
    static let lowBatteryCutoff = 20

    @Published private(set) var isEnabled: Bool
    @Published private(set) var isPreventingSleep = false
    @Published private(set) var message: String?
    @Published private(set) var activeCount = 0
    @Published private(set) var turnsOffBluetoothOnSleep: Bool

    private static let enabledKey = "keepAwakeWhileAgentsRun"
    private static let ownsSettingKey = "ownsDisabledSleepSetting"
    private static let authorizationVersionKey = "sleepAuthorizationVersion"
    private static let authorizationVersion = 2
    private static let sudoersPath = "/private/etc/sudoers.d/agentwatch_sleep"
    private var watchdog: Process?
    private var batteryTimer: Timer?
    private var bluetoothSleepObserver: NSObjectProtocol?
    private var bluetoothPermissionManager: CBCentralManager?

    init(defaults: UserDefaults = .standard) {
        self.defaults = defaults
        isEnabled = defaults.bool(forKey: Self.enabledKey)
        turnsOffBluetoothOnSleep = defaults.bool(forKey: Self.turnsOffBluetoothOnSleepKey)
        super.init()
        bluetoothSleepObserver = NSWorkspace.shared.notificationCenter.addObserver(
            forName: NSWorkspace.willSleepNotification,
            object: nil,
            queue: .main
        ) { [weak self] _ in
            guard self?.turnsOffBluetoothOnSleep == true else { return }
            guard CBManager.authorization == .allowedAlways else { return }
            setBluetoothPowerState(0)
        }
        if turnsOffBluetoothOnSleep {
            setTurnsOffBluetoothOnSleep(true)
        }
        if defaults.bool(forKey: Self.ownsSettingKey) {
            restoreNormalSleep()
        }
    }

    deinit {
        if let bluetoothSleepObserver {
            NSWorkspace.shared.notificationCenter.removeObserver(bluetoothSleepObserver)
        }
    }

    private let defaults: UserDefaults
    private static let turnsOffBluetoothOnSleepKey = "turnOffBluetoothOnSleep"
    var canRestore: Bool { isPreventingSleep || defaults.bool(forKey: Self.ownsSettingKey) }

    static func shouldPreventSleep(enabled: Bool, activeCount: Int) -> Bool {
        enabled && activeCount > 0
    }

    static var authorizationScriptSource: String {
        let shell = [
            "set -e",
            "tmp=$(/usr/bin/mktemp /private/tmp/agentwatch_sleep.XXXXXX)",
            "trap '/bin/rm -f \"$tmp\"' EXIT",
            "/usr/bin/printf '%s\\n' 'Cmnd_Alias PMSET_AGENTWATCH = /usr/bin/pmset -a disablesleep 1, /usr/bin/pmset -a disablesleep 0, /usr/bin/pmset sleepnow' '%admin ALL=(root) NOPASSWD: PMSET_AGENTWATCH' > \"$tmp\"",
            "/bin/chmod 440 \"$tmp\"",
            "/usr/sbin/visudo -cf \"$tmp\" >/dev/null",
            "/usr/bin/install -o root -g wheel -m 440 \"$tmp\" \(sudoersPath)"
        ].joined(separator: "; ")
        let escaped = shell.replacingOccurrences(of: "\\", with: "\\\\").replacingOccurrences(of: "\"", with: "\\\"")
        return "do shell script \"\(escaped)\" with administrator privileges"
    }

    func setEnabled(_ enabled: Bool) {
        message = nil
        if enabled && !installAuthorizationIfNeeded() {
            message = "Administrator authorization was not granted."
            return
        }
        isEnabled = enabled
        defaults.set(enabled, forKey: Self.enabledKey)
        reconcile()
    }

    func update(activeCount: Int) {
        self.activeCount = activeCount
        reconcile()
    }

    func setTurnsOffBluetoothOnSleep(_ enabled: Bool) {
        message = nil
        if enabled && (CBManager.authorization == .denied || CBManager.authorization == .restricted) {
            message = "Allow AgentWatch in System Settings → Privacy & Security → Bluetooth, then enable this option again."
            turnsOffBluetoothOnSleep = false
            defaults.set(false, forKey: Self.turnsOffBluetoothOnSleepKey)
            return
        }
        turnsOffBluetoothOnSleep = enabled
        defaults.set(enabled, forKey: Self.turnsOffBluetoothOnSleepKey)
        if enabled && CBManager.authorization == .notDetermined {
            bluetoothPermissionManager = CBCentralManager(delegate: self, queue: .main, options: [
                CBCentralManagerOptionShowPowerAlertKey: false
            ])
        }
    }

    func centralManagerDidUpdateState(_ central: CBCentralManager) {
        if turnsOffBluetoothOnSleep && central.state == .unauthorized {
            setTurnsOffBluetoothOnSleep(true)
        }
    }

    func restoreNormalSleep() {
        guard defaults.bool(forKey: Self.ownsSettingKey) || isPreventingSleep else { return }
        let shouldSleep = isLidClosed()
        if setSleepDisabled(false) {
            defaults.set(false, forKey: Self.ownsSettingKey)
            isPreventingSleep = false
            stopWatchdog()
            stopBatteryMonitoring()
            message = nil
            if shouldSleep && !runPMSet(["sleepnow"]) {
                message = "Normal sleep was restored, but macOS could not be put to sleep."
            }
        } else {
            message = "Could not restore normal sleep. Reinstall authorization and try again."
        }
    }

    private func reconcile() {
        if Self.shouldPreventSleep(enabled: isEnabled, activeCount: activeCount) {
            preventSleep()
        } else {
            restoreNormalSleep()
        }
    }

    private func preventSleep() {
        guard !isPreventingSleep else { return }
        guard installAuthorizationIfNeeded() else {
            message = "Administrator authorization was not granted."
            return
        }
        guard batteryPercent().map({ $0 > Self.lowBatteryCutoff }) ?? true else {
            isEnabled = false
            defaults.set(false, forKey: Self.enabledKey)
            message = "Keep-awake stopped because the battery is at or below \(Self.lowBatteryCutoff)%."
            return
        }
        guard setSleepDisabled(true) else {
            message = "Could not disable sleep. Re-enable the feature to repair authorization."
            return
        }
        defaults.set(true, forKey: Self.ownsSettingKey)
        isPreventingSleep = true
        guard startWatchdog() else {
            restoreNormalSleep()
            message = "Could not start crash recovery; normal sleep was restored."
            return
        }
        startBatteryMonitoring()
    }

    private func installAuthorizationIfNeeded() -> Bool {
        if defaults.integer(forKey: Self.authorizationVersionKey) >= Self.authorizationVersion,
           FileManager.default.fileExists(atPath: Self.sudoersPath),
           setSleepDisabled(false) {
            return true
        }

        let script = NSAppleScript(source: Self.authorizationScriptSource)
        var error: NSDictionary?
        script?.executeAndReturnError(&error)
        guard error == nil && setSleepDisabled(false) else { return false }
        defaults.set(Self.authorizationVersion, forKey: Self.authorizationVersionKey)
        return true
    }

    @discardableResult
    private func setSleepDisabled(_ disabled: Bool) -> Bool {
        runPMSet(["-a", "disablesleep", disabled ? "1" : "0"])
    }

    private func runPMSet(_ arguments: [String]) -> Bool {
        let process = Process()
        process.executableURL = URL(fileURLWithPath: "/usr/bin/sudo")
        process.arguments = ["-n", "/usr/bin/pmset"] + arguments
        process.standardOutput = FileHandle.nullDevice
        process.standardError = FileHandle.nullDevice
        do {
            try process.run()
            process.waitUntilExit()
            return process.terminationStatus == 0
        } catch {
            return false
        }
    }

    private func startWatchdog() -> Bool {
        guard watchdog == nil else { return true }
        let process = Process()
        process.executableURL = URL(fileURLWithPath: "/bin/sh")
        process.arguments = ["-c", "while /bin/kill -0 \(ProcessInfo.processInfo.processIdentifier) 2>/dev/null; do /bin/sleep 2; done; /usr/bin/sudo -n /usr/bin/pmset -a disablesleep 0; if /usr/sbin/ioreg -r -n IOPMrootDomain -d 1 | /usr/bin/grep -q '\\\"AppleClamshellState\\\" = Yes'; then /usr/bin/sudo -n /usr/bin/pmset sleepnow; fi"]
        process.standardOutput = FileHandle.nullDevice
        process.standardError = FileHandle.nullDevice
        try? process.run()
        watchdog = process.isRunning ? process : nil
        return watchdog != nil
    }

    private func stopWatchdog() {
        watchdog?.terminate()
        watchdog = nil
    }

    private func startBatteryMonitoring() {
        batteryTimer?.invalidate()
        batteryTimer = Timer.scheduledTimer(withTimeInterval: 30, repeats: true) { [weak self] _ in
            guard let self, let percent = self.batteryPercent(), percent <= Self.lowBatteryCutoff else { return }
            self.isEnabled = false
            self.defaults.set(false, forKey: Self.enabledKey)
            self.restoreNormalSleep()
            self.message = "Keep-awake stopped at \(percent)% battery."
        }
    }

    private func stopBatteryMonitoring() {
        batteryTimer?.invalidate()
        batteryTimer = nil
    }

    private func batteryPercent() -> Int? {
        guard let snapshot = IOPSCopyPowerSourcesInfo()?.takeRetainedValue(),
              let sources = IOPSCopyPowerSourcesList(snapshot)?.takeRetainedValue() as? [CFTypeRef] else { return nil }
        for source in sources {
            guard let description = IOPSGetPowerSourceDescription(snapshot, source)?.takeUnretainedValue() as? [String: Any],
                  let current = description[kIOPSCurrentCapacityKey] as? Int,
                  let maximum = description[kIOPSMaxCapacityKey] as? Int,
                  maximum > 0 else { continue }
            return current * 100 / maximum
        }
        return nil
    }

    private func isLidClosed() -> Bool {
        let service = IOServiceGetMatchingService(kIOMainPortDefault, IOServiceMatching("IOPMrootDomain"))
        guard service != IO_OBJECT_NULL else { return false }
        defer { IOObjectRelease(service) }
        return IORegistryEntryCreateCFProperty(service, "AppleClamshellState" as CFString, kCFAllocatorDefault, 0)?
            .takeRetainedValue() as? Bool ?? false
    }
}

struct SleepControls: View {
    @ObservedObject var manager: SleepManager
    @State private var showingWarning = false

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            Toggle("Keep awake while agents run", isOn: Binding(
                get: { manager.isEnabled },
                set: { enabled in
                    if enabled { showingWarning = true } else { manager.setEnabled(false) }
                }
            ))

            Toggle("Turn off Bluetooth when Mac sleeps", isOn: Binding(
                get: { manager.turnsOffBluetoothOnSleep },
                set: { manager.setTurnsOffBluetoothOnSleep($0) }
            ))
            .toggleStyle(.checkbox)
            .help("Requires Bluetooth permission and AgentWatch to remain running in the menu bar.")

            if showingWarning {
                Text("The Mac may stay awake with its lid closed. Keep it ventilated and do not place it in a bag while agents are running.")
                    .font(.caption)
                    .foregroundColor(.orange)

                HStack {
                    Spacer()
                    Button("Cancel") { showingWarning = false }
                    Button("Enable") {
                        showingWarning = false
                        manager.setEnabled(true)
                    }
                    .buttonStyle(.borderedProminent)
                }
            }

            Text(manager.isPreventingSleep ? "Active — \(manager.activeCount) agent\(manager.activeCount == 1 ? "" : "s") running" : "Normal sleep is enabled")
                .font(.caption)
                .foregroundColor(manager.isPreventingSleep ? .green : .secondary)

            if let message = manager.message {
                Text(message).font(.caption).foregroundColor(.orange)
            }

            Button("Restore Normal Sleep") { manager.setEnabled(false) }
                .disabled(!manager.canRestore)
        }
    }
}
