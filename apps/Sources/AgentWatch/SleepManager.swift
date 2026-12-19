import AppKit
import CoreBluetooth
import IOBluetooth
import IOKit
import IOKit.ps
import SwiftUI

@_silgen_name("IOBluetoothPreferenceSetControllerPowerState")
private func setBluetoothPowerState(_ state: Int32)

enum RemoteAwakeState: Equatable {
    case off
    case agentsActive
    case idle(since: Date)

    var isEnabled: Bool { self != .off }

    func deadline(timeout: TimeInterval) -> Date? {
        guard case let .idle(since) = self else { return nil }
        return since.addingTimeInterval(timeout)
    }

    func updated(activeCount: Int, now: Date, timeout: TimeInterval) -> Self {
        guard isEnabled else { return .off }
        if let deadline = deadline(timeout: timeout), now >= deadline { return .off }
        if activeCount > 0 { return .agentsActive }
        if case .idle = self { return self }
        return .idle(since: now)
    }
}

final class SleepManager: NSObject, ObservableObject, CBCentralManagerDelegate {
    static let lowBatteryCutoff = 20
    static let idleTimeoutOptions = [15, 30, 60, 120, 240, 480]

    @Published private(set) var isEnabled: Bool
    @Published private(set) var remoteAwakeState: RemoteAwakeState = .off
    @Published private(set) var idleTimeoutMinutes: Int
    @Published private(set) var isPreventingSleep = false
    @Published private(set) var message: String?
    @Published private(set) var activeCount = 0
    @Published private(set) var turnsOffBluetoothOnSleep: Bool

    private static let enabledKey = "keepAwakeWhileAgentsRun"
    private static let idleTimeoutKey = "remoteAwakeIdleTimeoutMinutes"
    private static let ownsSettingKey = "ownsDisabledSleepSetting"
    private static let authorizationVersionKey = "sleepAuthorizationVersion"
    private static let authorizationVersion = 2
    private static let sudoersPath = "/private/etc/sudoers.d/agentwatch_sleep"
    private var watchdog: Process?
    private var batteryTimer: Timer?
    private var idleTimer: Timer?
    private var bluetoothSleepObserver: NSObjectProtocol?
    private var bluetoothPermissionManager: CBCentralManager?

    init(defaults: UserDefaults = .standard) {
        self.defaults = defaults
        isEnabled = defaults.bool(forKey: Self.enabledKey)
        let savedTimeout = defaults.integer(forKey: Self.idleTimeoutKey)
        idleTimeoutMinutes = Self.idleTimeoutOptions.contains(savedTimeout) ? savedTimeout : 120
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
        idleTimer?.invalidate()
        if let bluetoothSleepObserver {
            NSWorkspace.shared.notificationCenter.removeObserver(bluetoothSleepObserver)
        }
    }

    private let defaults: UserDefaults
    private static let turnsOffBluetoothOnSleepKey = "turnOffBluetoothOnSleep"
    var canRestore: Bool { remoteAwakeState.isEnabled || isPreventingSleep || defaults.bool(forKey: Self.ownsSettingKey) }
    var idleDeadline: Date? { remoteAwakeState.deadline(timeout: idleTimeout) }
    private var idleTimeout: TimeInterval { TimeInterval(idleTimeoutMinutes) * 60 }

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
        if enabled && !isPreventingSleep && !installAuthorizationIfNeeded() {
            message = "Administrator authorization was not granted."
            return
        }
        isEnabled = enabled
        defaults.set(enabled, forKey: Self.enabledKey)
        reconcile()
    }

    func setRemoteAwakeEnabled(_ enabled: Bool) {
        guard enabled != remoteAwakeState.isEnabled else { return }
        message = nil
        if enabled && !isPreventingSleep && !installAuthorizationIfNeeded() {
            message = "Administrator authorization was not granted."
            return
        }
        remoteAwakeState = enabled ? .agentsActive : .off
        reconcile()
    }

    func setIdleTimeoutMinutes(_ minutes: Int) {
        guard Self.idleTimeoutOptions.contains(minutes), minutes != idleTimeoutMinutes else { return }
        idleTimeoutMinutes = minutes
        defaults.set(minutes, forKey: Self.idleTimeoutKey)
        reconcile()
    }

    func stopKeepingAwake() {
        remoteAwakeState = .off
        setEnabled(false)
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
        let nextState = remoteAwakeState.updated(activeCount: activeCount, now: Date(), timeout: idleTimeout)
        if nextState != remoteAwakeState { remoteAwakeState = nextState }
        scheduleIdleTimer()

        if remoteAwakeState.isEnabled || Self.shouldPreventSleep(enabled: isEnabled, activeCount: activeCount) {
            preventSleep()
        } else {
            restoreNormalSleep()
        }
    }

    private func scheduleIdleTimer() {
        let deadline = idleDeadline
        guard idleTimer?.fireDate != deadline else { return }
        idleTimer?.invalidate()
        idleTimer = nil
        guard let deadline else { return }

        let timer = Timer(fire: deadline, interval: 0, repeats: false) { [weak self] timer in
            guard let self, self.idleTimer === timer else { return }
            self.idleTimer = nil
            self.reconcile()
        }
        idleTimer = timer
        RunLoop.main.add(timer, forMode: .common)
    }

    private func preventSleep() {
        guard !isPreventingSleep else { return }
        guard installAuthorizationIfNeeded() else {
            message = "Administrator authorization was not granted."
            return
        }
        guard batteryPercent().map({ $0 > Self.lowBatteryCutoff }) ?? true else {
            stopKeepingAwake()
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
            self.stopKeepingAwake()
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
    private enum Mode {
        case whileAgentsRun, remoteAccess
    }

    @ObservedObject var manager: SleepManager
    @State private var pendingMode: Mode?

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            Toggle("Keep awake while agents run", isOn: Binding(
                get: { manager.isEnabled },
                set: { enabled in
                    if enabled { pendingMode = .whileAgentsRun } else { manager.setEnabled(false) }
                }
            ))

            Toggle("Keep awake for remote access", isOn: Binding(
                get: { manager.remoteAwakeState.isEnabled },
                set: { enabled in
                    if enabled { pendingMode = .remoteAccess } else { manager.setRemoteAwakeEnabled(false) }
                }
            ))

            Picker("Remote idle timeout", selection: Binding(
                get: { manager.idleTimeoutMinutes },
                set: { manager.setIdleTimeoutMinutes($0) }
            )) {
                ForEach(SleepManager.idleTimeoutOptions, id: \.self) { minutes in
                    Text(Duration.seconds(minutes * 60).formatted(.units(allowed: [.hours, .minutes])))
                        .tag(minutes)
                }
            }
            .pickerStyle(.menu)

            Toggle("Turn off Bluetooth when Mac sleeps", isOn: Binding(
                get: { manager.turnsOffBluetoothOnSleep },
                set: { manager.setTurnsOffBluetoothOnSleep($0) }
            ))
            .toggleStyle(.checkbox)
            .help("Requires Bluetooth permission and AgentWatch to remain running in the menu bar.")

            if let mode = pendingMode {
                Text("The Mac may stay awake with its lid closed. Keep it ventilated and out of bags while keep-awake is active.")
                    .font(.caption)
                    .foregroundColor(.orange)

                HStack {
                    Spacer()
                    Button("Cancel") { pendingMode = nil }
                    Button("Enable") {
                        pendingMode = nil
                        switch mode {
                        case .whileAgentsRun: manager.setEnabled(true)
                        case .remoteAccess: manager.setRemoteAwakeEnabled(true)
                        }
                    }
                    .buttonStyle(.borderedProminent)
                }
            }

            sleepStatus
                .font(.caption)
                .foregroundColor(manager.isPreventingSleep ? .green : .secondary)

            if let message = manager.message {
                Text(message).font(.caption).foregroundColor(.orange)
            }

            Button("Restore Normal Sleep") { manager.stopKeepingAwake() }
                .disabled(!manager.canRestore)
        }
    }

    private var sleepStatus: Text {
        if !manager.isPreventingSleep { return Text("Normal sleep is enabled") }
        if let deadline = manager.idleDeadline {
            return Text("Normal sleep resumes in \(deadline, style: .timer)")
        }
        return Text("Active — \(manager.activeCount) agent\(manager.activeCount == 1 ? "" : "s") running")
    }
}
