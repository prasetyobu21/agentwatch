import AppKit
import SwiftUI

enum PendingSleepMode: Equatable {
    case whileAgentsRun
    case remoteAccess
}

struct AgentWatchPanel: View {
    @ObservedObject var client: DaemonClient
    @ObservedObject var sleepManager: SleepManager

    // SwiftUI's @State macro plugin ships only with full Xcode; the Command
    // Line Tools toolchain needs the expanded storage written out by hand.
    private var _pendingSleep: State<PendingSleepMode?> = State(initialValue: nil)
    private var pendingSleep: PendingSleepMode? {
        get { _pendingSleep.wrappedValue }
        nonmutating set { _pendingSleep.wrappedValue = newValue }
    }

    var body: some View {
        PanelContentView(
            status: PanelFormat.statusModel(for: client.sessions.values.map {
                PanelSessionSnapshot(agent: $0.agent, state: $0.state, sessionID: $0.sessionID, isActive: $0.isActive)
            }),
            isRefreshingUsage: client.isLoadingUsage,
            usage: usageModel(),
            keepAwake: keepAwakeModel(),
            keepAwakeActions: keepAwakeActions,
            isConnected: client.isConnected,
            onRefreshUsage: { client.fetchUsage(force: true) },
            onQuit: { NSApplication.shared.terminate(nil) }
        )
        .onAppear {
            client.fetchUsage()
        }
    }

    // MARK: - Usage

    private func usageModel() -> PanelUsageModel {
        let providers = client.usageProviders.map { provider -> PanelUsageProviderModel in
            let windows = (provider.windows ?? []).map { window in
                PanelUsageWindowModel(
                    id: window.id,
                    label: PanelFormat.shortWindowLabel(window.label),
                    percent: window.usedPercent,
                    resetText: PanelFormat.compactResetText(resetText: window.resetText, resetsAt: window.resetsAt) ?? ""
                )
            }
            let hasWindows = !(provider.windows?.isEmpty ?? true)
            let errorText: String? = (provider.error != nil && !hasWindows) ? provider.error : nil
            let warningText: String? = provider.stale == true ? "Refresh failed; showing cached data" : nil
            let messageText: String? = (provider.message?.isEmpty == false) ? provider.message : nil
            return PanelUsageProviderModel(
                id: provider.provider,
                name: provider.provider,
                barColor: PanelColors.providerBar(provider.provider),
                windows: windows,
                errorText: errorText,
                warningText: warningText,
                messageText: messageText
            )
        }
        let freshnessSince = client.usageProviders
            .compactMap { PanelFormat.parseISO8601($0.updatedAt) }
            .max()
        let errorText: String? = (client.usageError != nil && providers.isEmpty) ? client.usageError : nil
        return PanelUsageModel(
            freshnessSince: providers.isEmpty ? nil : freshnessSince,
            isLoading: client.isLoadingUsage,
            errorText: errorText,
            providers: providers
        )
    }

    // MARK: - Keep awake

    private func keepAwakeModel() -> PanelKeepAwakeModel {
        let remoteEnabled = sleepManager.remoteAwakeState.isEnabled
        let preventingSleep = sleepManager.isPreventingSleep
        let activeCount = max(sleepManager.activeCount, 0)

        let primaryOn = sleepManager.isEnabled || pendingSleep == .whileAgentsRun
        let remoteOn = remoteEnabled || pendingSleep == .remoteAccess

        let caption: String
        let captionActive: Bool
        if preventingSleep {
            if sleepManager.isEnabled && activeCount > 0 {
                caption = "Active while \(activeCount) agent\(activeCount == 1 ? " is" : "s are") running"
            } else {
                caption = "Active while remote access is on"
            }
            captionActive = true
        } else if sleepManager.isEnabled {
            caption = "On — starts when agents run"
            captionActive = true
        } else {
            caption = "Mac sleeps normally"
            captionActive = false
        }

        let hint: PanelSleepHint
        if let deadline = sleepManager.idleDeadline {
            hint = .countdown(prefix: "Normal sleep resumes in", deadline: deadline)
        } else if preventingSleep {
            hint = .text(remoteEnabled ? "Auto-restores when idle" : "Auto-restores when agents finish")
        } else {
            hint = .text("Normal sleep is enabled")
        }

        return PanelKeepAwakeModel(
            isOn: preventingSleep || sleepManager.isEnabled || remoteEnabled,
            primaryOn: primaryOn,
            primaryCaption: caption,
            primaryCaptionActive: captionActive,
            remoteOn: remoteOn,
            showIdleTimeout: remoteOn,
            idleTimeoutLabel: PanelFormat.durationLabel(minutes: sleepManager.idleTimeoutMinutes),
            idleTimeoutOptions: SleepManager.idleTimeoutOptions.map {
                PanelIdleTimeoutOption(minutes: $0, label: PanelFormat.durationLabel(minutes: $0))
            },
            bluetoothOn: sleepManager.turnsOffBluetoothOnSleep,
            pendingWarning: pendingSleep == nil ? nil : PanelFormat.pendingSleepWarning,
            message: sleepManager.message,
            hint: hint,
            showRestore: preventingSleep || remoteEnabled
        )
    }

    private var keepAwakeActions: PanelKeepAwakeActions {
        PanelKeepAwakeActions(
            togglePrimary: togglePrimary,
            toggleRemote: toggleRemote,
            selectIdleTimeout: { minutes in
                sleepManager.setIdleTimeoutMinutes(minutes)
            },
            toggleBluetooth: {
                sleepManager.setTurnsOffBluetoothOnSleep(!sleepManager.turnsOffBluetoothOnSleep)
            },
            cancelPending: {
                pendingSleep = nil
            },
            confirmPending: confirmPending,
            restore: {
                pendingSleep = nil
                sleepManager.stopKeepingAwake()
            }
        )
    }

    private func togglePrimary() {
        if pendingSleep == .whileAgentsRun {
            pendingSleep = nil
        } else if sleepManager.isEnabled {
            pendingSleep = nil
            sleepManager.setEnabled(false)
        } else {
            pendingSleep = .whileAgentsRun
        }
    }

    private func toggleRemote() {
        if pendingSleep == .remoteAccess {
            pendingSleep = nil
        } else if sleepManager.remoteAwakeState.isEnabled {
            sleepManager.setRemoteAwakeEnabled(false)
        } else {
            pendingSleep = .remoteAccess
        }
    }

    private func confirmPending() {
        guard let mode = pendingSleep else { return }
        pendingSleep = nil
        switch mode {
        case .whileAgentsRun:
            sleepManager.setEnabled(true)
        case .remoteAccess:
            sleepManager.setRemoteAwakeEnabled(true)
        }
    }
}
