import SwiftUI

// MARK: - Theme

extension Color {
    init(hex: UInt32, opacity: Double = 1) {
        self.init(
            .sRGB,
            red: Double((hex >> 16) & 0xFF) / 255,
            green: Double((hex >> 8) & 0xFF) / 255,
            blue: Double(hex & 0xFF) / 255,
            opacity: opacity
        )
    }
}

enum PanelColors {
    static let background = Color(hex: 0x131518)
    static let border = Color.white.opacity(0.071)

    static let ocean = Color(hex: 0x1287B4)
    static let oceanBright = Color(hex: 0x5BC2E7)
    static let oceanButton = Color(hex: 0x0E7BA6)

    static let textPrimary = Color(hex: 0xF2F4F6)
    static let textStrong = Color(hex: 0xECEFF2)
    static let sectionTitle = Color(hex: 0x8A919A)
    static let rowLabel = Color(hex: 0xA3AAB3)
    static let secondary = Color(hex: 0x7E858E)
    static let tertiary = Color(hex: 0x6E757E)
    static let faint = Color(hex: 0x636A73)
    static let reset = Color(hex: 0x828993)
    static let iconMuted = Color(hex: 0x7E858E)
    static let eyeOutline = Color(hex: 0xD5DAE0)
    static let quitText = Color(hex: 0x9AA1AB)
    static let menuValue = Color(hex: 0xD5D9E0)

    static let hairline = Color.white.opacity(0.059)
    static let track = Color.white.opacity(0.078)
    static let switchOffTrack = Color.white.opacity(0.09)
    static let switchOffBorder = Color.white.opacity(0.063)
    static let switchOffKnob = Color(hex: 0x8A919A)
    static let checkboxFill = Color.white.opacity(0.031)
    static let checkboxBorder = Color.white.opacity(0.18)
    static let chipFill = Color.white.opacity(0.04)
    static let chipBorder = Color.white.opacity(0.078)

    static let amber = Color(hex: 0xF5B45A)
    static let green = Color(hex: 0x4ADE9B)

    static let claude = Color(hex: 0xE58B5C)
    static let codex = Color(hex: 0x3ECFA8)
    static let opencode = Color(hex: 0x9B8CFF)

    static func providerBar(_ provider: String) -> Color {
        Color(hex: PanelFormat.providerBarHex(provider))
    }
}

// MARK: - Formatting and models

enum PanelFormat {
    static let pendingSleepWarning = "The Mac may stay awake with its lid closed. Keep it ventilated and out of bags while keep-awake is active."

    static func providerBarHex(_ provider: String) -> UInt32 {
        switch provider.trimmingCharacters(in: .whitespacesAndNewlines).lowercased() {
        case "claude": return 0xE58B5C
        case "codex": return 0x3ECFA8
        case "opencode": return 0x9B8CFF
        default: return 0x1287B4
        }
    }

    static func shortWindowLabel(_ label: String) -> String {
        switch label {
        case "Current session": return "Session"
        case "Current week (all models)": return "Week · all"
        case "Current week (Fable)": return "Week · Fable"
        case "5-hour limit": return "5-hour"
        case "Current month": return "Month"
        case "Console budget": return "Budget"
        default:
            if label.hasPrefix("Console budget ") {
                return label.replacingOccurrences(of: "Console budget ", with: "Budget ")
            }
            return label
        }
    }

    static func percentText(_ percent: Double) -> String {
        let value = min(max(percent, 0), 100)
        if value.rounded() == value {
            return "\(Int(value))%"
        }
        return String(format: "%.1f%%", value)
    }

    static func durationLabel(minutes: Int) -> String {
        if minutes > 0, minutes % 60 == 0 {
            let hours = minutes / 60
            return "\(hours) hour\(hours == 1 ? "" : "s")"
        }
        return "\(minutes) minutes"
    }

    static func freshnessText(since: Date?, now: Date = Date()) -> String? {
        guard let since else { return nil }
        let interval = max(0, now.timeIntervalSince(since))
        if interval < 60 { return "Updated just now" }
        if interval < 3600 { return "Updated \(Int(interval / 60))m ago" }
        if interval < 86400 { return "Updated \(Int(interval / 3600))h ago" }
        return "Updated \(monthDayFormatter.string(from: since))"
    }

    static func parseISO8601(_ value: String) -> Date? {
        if let date = fractionalISOFormatter.date(from: value) { return date }
        return plainISOFormatter.date(from: value)
    }

    /// Compact reset label shown in the panel, e.g. "resets 2:30 PM", "resets Sun 9 AM".
    static func compactResetText(
        resetText: String?,
        resetsAt: Int64?,
        now: Date = Date(),
        calendar: Calendar = .current
    ) -> String? {
        if let resetsAt, resetsAt > 0 {
            let date = Date(timeIntervalSince1970: TimeInterval(resetsAt))
            let time = timeLabel(for: date, calendar: calendar)
            if calendar.isDate(date, inSameDayAs: now) {
                return "resets \(time)"
            }
            let days = calendar.dateComponents(
                [.day],
                from: calendar.startOfDay(for: now),
                to: calendar.startOfDay(for: date)
            ).day ?? 0
            if days > 0 && days < 7 {
                return "resets \(weekdayFormatter.string(from: date)) \(time)"
            }
            return "resets \(monthDayFormatter.string(from: date))"
        }
        if let resetText {
            let trimmed = resetText.trimmingCharacters(in: .whitespacesAndNewlines)
            if !trimmed.isEmpty { return normalizedResetText(trimmed) }
        }
        return nil
    }

    static func statusModel(for sessions: [PanelSessionSnapshot]) -> PanelStatusModel {
        let active = sessions.filter(\.isActive)
        let permissions = sorted(active.filter { $0.state == "permission_required" })
        let inputs = sorted(active.filter { $0.state == "input_required" })

        if permissions.count == 1, let session = permissions.first {
            return PanelStatusModel(
                text: "\(agentDisplayName(session.agent)) is asking for permission",
                isWaiting: true
            )
        }
        if permissions.count > 1 {
            return PanelStatusModel(text: "\(permissions.count) agents are asking for permission", isWaiting: true)
        }
        if inputs.count == 1, let session = inputs.first {
            return PanelStatusModel(
                text: "\(agentDisplayName(session.agent)) is waiting for your input",
                isWaiting: true
            )
        }
        if inputs.count > 1 {
            return PanelStatusModel(text: "\(inputs.count) agents are waiting for input", isWaiting: true)
        }
        if active.count == 1, let session = active.first {
            let verb = session.state == "starting" ? "starting" : "working"
            return PanelStatusModel(
                text: "\(agentDisplayName(session.agent)) is \(verb)",
                isWaiting: false
            )
        }
        if active.count > 1 {
            return PanelStatusModel(text: "\(active.count) agents are working", isWaiting: false)
        }
        return PanelStatusModel(text: "All quiet", isWaiting: false)
    }

    private static func sorted(_ sessions: [PanelSessionSnapshot]) -> [PanelSessionSnapshot] {
        sessions.sorted { lhs, rhs in
            let left = lhs.agent.lowercased()
            let right = rhs.agent.lowercased()
            if left != right { return left < right }
            return lhs.sessionID < rhs.sessionID
        }
    }

    static func agentDisplayName(_ agent: String) -> String {
        let name = agent.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        switch name {
        case "claude": return "Claude Code"
        case "codex": return "Codex"
        case "opencode": return "OpenCode"
        case "hermes": return "Hermes"
        case "agy", "antigravity": return "Antigravity"
        case "gemini": return "Gemini"
        case "": return "An agent"
        default:
            return name
                .split(whereSeparator: { $0 == "-" || $0 == "_" || $0 == " " })
                .map { $0.prefix(1).uppercased() + $0.dropFirst() }
                .joined(separator: " ")
        }
    }

    private static func normalizedResetText(_ raw: String) -> String {
        var text = raw
        text = text.replacingOccurrences(of: #"\s*\([^)]*\)\s*$"#, with: "", options: .regularExpression)
        text = text.replacingOccurrences(of: " at ", with: " ", options: .caseInsensitive)
        text = text.replacingOccurrences(of: #"\s+"#, with: " ", options: .regularExpression)
        text = normalizeMeridiem(in: text)
        return "resets \(text)"
    }

    private static func normalizeMeridiem(in input: String) -> String {
        var text = input
        if let join = try? NSRegularExpression(pattern: "(?i)(\\d)(am|pm)\\b") {
            text = join.stringByReplacingMatches(
                in: text,
                range: NSRange(text.startIndex..., in: text),
                withTemplate: "$1 $2"
            )
        }
        guard let upper = try? NSRegularExpression(pattern: "(?i)\\b(am|pm)\\b") else { return text }
        let source = text as NSString
        var result = ""
        var last = 0
        for match in upper.matches(in: text, range: NSRange(location: 0, length: source.length)) {
            result += source.substring(with: NSRange(location: last, length: match.range.location - last))
            result += source.substring(with: match.range).uppercased()
            last = match.range.location + match.range.length
        }
        result += source.substring(from: last)
        return result
    }

    private static func timeLabel(for date: Date, calendar: Calendar) -> String {
        let components = calendar.dateComponents([.hour, .minute], from: date)
        let hour24 = components.hour ?? 0
        let minute = components.minute ?? 0
        let period = hour24 < 12 ? "AM" : "PM"
        var hour = hour24 % 12
        if hour == 0 { hour = 12 }
        if minute == 0 { return "\(hour) \(period)" }
        return String(format: "%d:%02d %@", hour, minute, period)
    }

    private static let weekdayFormatter: DateFormatter = {
        let formatter = DateFormatter()
        formatter.locale = Locale(identifier: "en_US_POSIX")
        formatter.dateFormat = "EEE"
        return formatter
    }()

    private static let monthDayFormatter: DateFormatter = {
        let formatter = DateFormatter()
        formatter.locale = Locale(identifier: "en_US_POSIX")
        formatter.dateFormat = "MMM d"
        return formatter
    }()

    private static let fractionalISOFormatter: ISO8601DateFormatter = {
        let formatter = ISO8601DateFormatter()
        formatter.formatOptions = [.withInternetDateTime, .withFractionalSeconds]
        return formatter
    }()

    private static let plainISOFormatter: ISO8601DateFormatter = {
        let formatter = ISO8601DateFormatter()
        formatter.formatOptions = [.withInternetDateTime]
        return formatter
    }()
}

struct PanelStatusModel {
    let text: String
    let isWaiting: Bool
}

struct PanelSessionSnapshot {
    let agent: String
    let state: String
    let sessionID: String
    let isActive: Bool
}

struct PanelUsageWindowModel: Identifiable {
    let id: String
    let label: String
    let percent: Double
    let resetText: String
}

struct PanelUsageProviderModel: Identifiable {
    let id: String
    let name: String
    let barColor: Color
    let windows: [PanelUsageWindowModel]
    let errorText: String?
    let warningText: String?
    let messageText: String?
}

struct PanelUsageModel {
    let freshnessSince: Date?
    let isLoading: Bool
    let errorText: String?
    let providers: [PanelUsageProviderModel]
}

enum PanelSleepHint {
    case text(String)
    case countdown(prefix: String, deadline: Date)
}

struct PanelIdleTimeoutOption: Identifiable {
    let minutes: Int
    let label: String
    var id: Int { minutes }
}

struct PanelKeepAwakeModel {
    var isOn: Bool
    var primaryOn: Bool
    var primaryCaption: String
    var primaryCaptionActive: Bool
    var remoteOn: Bool
    var showIdleTimeout: Bool
    var idleTimeoutLabel: String
    var idleTimeoutOptions: [PanelIdleTimeoutOption]
    var bluetoothOn: Bool
    var pendingWarning: String?
    var message: String?
    var hint: PanelSleepHint
    var showRestore: Bool
}

struct PanelKeepAwakeActions {
    var togglePrimary: () -> Void = {}
    var toggleRemote: () -> Void = {}
    var selectIdleTimeout: (Int) -> Void = { _ in }
    var toggleBluetooth: () -> Void = {}
    var cancelPending: () -> Void = {}
    var confirmPending: () -> Void = {}
    var restore: () -> Void = {}
}

// MARK: - Panel views

struct PanelContentView: View {
    let status: PanelStatusModel
    let isRefreshingUsage: Bool
    let usage: PanelUsageModel
    let keepAwake: PanelKeepAwakeModel
    let keepAwakeActions: PanelKeepAwakeActions
    let isConnected: Bool
    let onRefreshUsage: () -> Void
    let onQuit: () -> Void

    var body: some View {
        VStack(alignment: .leading, spacing: 14) {
            PanelHeaderView(
                status: status,
                isRefreshingUsage: isRefreshingUsage,
                onRefresh: onRefreshUsage
            )
            PanelUsageView(model: usage)
            hairline
            PanelKeepAwakeView(model: keepAwake, actions: keepAwakeActions)
            hairline
            PanelFooterView(isConnected: isConnected, onQuit: onQuit)
        }
        .padding(.top, 16)
        .padding(.horizontal, 18)
        .padding(.bottom, 14)
        .frame(width: 320, alignment: .leading)
        .background(PanelColors.background)
    }

    private var hairline: some View {
        Rectangle()
            .fill(PanelColors.hairline)
            .frame(height: 1)
    }
}

struct EyeMark: View {
    var outline: Color = PanelColors.eyeOutline
    var pupil: Color = PanelColors.oceanBright

    var body: some View {
        Canvas { context, size in
            let width = size.width
            let height = size.height
            var eye = Path()
            eye.move(to: CGPoint(x: 0, y: height * 0.5))
            eye.addCurve(
                to: CGPoint(x: width, y: height * 0.5),
                control1: CGPoint(x: width * 0.188, y: height * 0.1),
                control2: CGPoint(x: width * 0.812, y: height * 0.1)
            )
            eye.addCurve(
                to: CGPoint(x: 0, y: height * 0.5),
                control1: CGPoint(x: width * 0.812, y: height * 0.9),
                control2: CGPoint(x: width * 0.188, y: height * 0.9)
            )
            eye.closeSubpath()
            context.stroke(eye, with: .color(outline), style: StrokeStyle(lineWidth: 1.6, lineJoin: .round))

            let diameter = height * (4.8 / 11.0)
            let pupilRect = CGRect(
                x: width / 2 - diameter / 2,
                y: height / 2 - diameter / 2,
                width: diameter,
                height: diameter
            )
            context.fill(Path(ellipseIn: pupilRect), with: .color(pupil))
        }
        .frame(width: 17, height: 11)
    }
}

private struct PanelHeaderView: View {
    let status: PanelStatusModel
    let isRefreshingUsage: Bool
    let onRefresh: () -> Void

    var body: some View {
        VStack(alignment: .leading, spacing: 4) {
            HStack(spacing: 8) {
                EyeMark()
                Text("AgentWatch")
                    .font(.system(size: 13.5, weight: .semibold))
                    .tracking(-0.1)
                    .foregroundColor(PanelColors.textPrimary)
                    .frame(maxWidth: .infinity, alignment: .leading)
                Button(action: onRefresh) {
                    Image(systemName: "arrow.clockwise")
                        .font(.system(size: 13, weight: .medium))
                        .foregroundColor(PanelColors.iconMuted)
                        .frame(width: 24, height: 24)
                        .contentShape(Rectangle())
                }
                .buttonStyle(.plain)
                .disabled(isRefreshingUsage)
                .opacity(isRefreshingUsage ? 0.5 : 1)
                .help("Refresh usage")
                .accessibilityLabel("Refresh usage")
            }
            Text(status.text)
                .font(.system(size: 11))
                .foregroundColor(status.isWaiting ? PanelColors.amber : PanelColors.secondary)
                .lineLimit(1)
        }
    }
}

private struct PanelUsageView: View {
    let model: PanelUsageModel

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            HStack(spacing: 8) {
                Text("Usage")
                    .font(.system(size: 11.5, weight: .medium))
                    .foregroundColor(PanelColors.sectionTitle)
                Spacer(minLength: 8)
                freshness
            }
            if model.providers.isEmpty {
                emptyState
            } else {
                VStack(alignment: .leading, spacing: 14) {
                    ForEach(model.providers) { provider in
                        providerView(provider)
                    }
                }
            }
        }
    }

    @ViewBuilder
    private var freshness: some View {
        if model.freshnessSince != nil {
            TimelineView(.periodic(from: .now, by: 30)) { context in
                if let text = PanelFormat.freshnessText(since: model.freshnessSince, now: context.date) {
                    Text(text)
                        .font(.system(size: 10.5))
                        .foregroundColor(PanelColors.faint)
                }
            }
        }
    }

    @ViewBuilder
    private var emptyState: some View {
        if let errorText = model.errorText {
            Text(errorText)
                .font(.system(size: 10.5))
                .foregroundColor(PanelColors.secondary)
                .fixedSize(horizontal: false, vertical: true)
        } else if model.isLoading {
            Text("Loading limits…")
                .font(.system(size: 10.5))
                .foregroundColor(PanelColors.secondary)
        }
    }

    private func providerView(_ provider: PanelUsageProviderModel) -> some View {
        VStack(alignment: .leading, spacing: 4) {
            Text(provider.name)
                .font(.system(size: 12.5, weight: .semibold))
                .tracking(-0.1)
                .foregroundColor(PanelColors.textStrong)
            if !provider.windows.isEmpty {
                VStack(alignment: .leading, spacing: 3) {
                    ForEach(provider.windows) { window in
                        windowRow(window, color: provider.barColor)
                    }
                }
            }
            if let errorText = provider.errorText {
                Text(errorText)
                    .font(.system(size: 10.5))
                    .foregroundColor(PanelColors.secondary)
                    .fixedSize(horizontal: false, vertical: true)
            }
            if let warningText = provider.warningText {
                Text(warningText)
                    .font(.system(size: 9.5))
                    .foregroundColor(PanelColors.amber)
            }
            if let messageText = provider.messageText, !messageText.isEmpty {
                Text(messageText)
                    .font(.system(size: 9.5))
                    .foregroundColor(PanelColors.amber)
                    .fixedSize(horizontal: false, vertical: true)
            }
        }
    }

    private func windowRow(_ window: PanelUsageWindowModel, color: Color) -> some View {
        HStack(spacing: 6) {
            Text(window.label)
                .font(.system(size: 10.5))
                .foregroundColor(PanelColors.sectionTitle)
                .lineLimit(1)
                .minimumScaleFactor(0.85)
                .frame(width: 68, alignment: .leading)
            UsageBar(percent: window.percent, color: color)
            Text(PanelFormat.percentText(window.percent))
                .font(.system(size: 11, weight: .semibold))
                .monospacedDigit()
                .foregroundColor(PanelColors.textStrong)
                .lineLimit(1)
                .minimumScaleFactor(0.85)
                .frame(width: 36, alignment: .trailing)
            Text(window.resetText)
                .font(.system(size: 9.5))
                .foregroundColor(PanelColors.reset)
                .lineLimit(1)
                .minimumScaleFactor(0.8)
                .frame(width: 80, alignment: .trailing)
        }
    }
}

private struct UsageBar: View {
    let percent: Double
    let color: Color

    var body: some View {
        GeometryReader { proxy in
            let fraction = min(max(percent, 0), 100) / 100
            let fillWidth = fraction > 0 ? max(proxy.size.width * fraction, 3) : 0
            ZStack(alignment: .leading) {
                Capsule().fill(PanelColors.track)
                Capsule()
                    .fill(color)
                    .frame(width: min(fillWidth, proxy.size.width))
            }
        }
        .frame(height: 3)
        .frame(maxWidth: .infinity)
        .accessibilityHidden(true)
    }
}

private struct OceanSwitch: View {
    let isOn: Bool
    let action: () -> Void

    var body: some View {
        Button(action: action) {
            ZStack(alignment: .leading) {
                Capsule()
                    .fill(isOn ? PanelColors.ocean : PanelColors.switchOffTrack)
                    .overlay(
                        Capsule().strokeBorder(isOn ? Color.clear : PanelColors.switchOffBorder, lineWidth: 1)
                    )
                Circle()
                    .fill(isOn ? Color.white : PanelColors.switchOffKnob)
                    .frame(width: 16, height: 16)
                    .shadow(color: isOn ? Color.black.opacity(0.3) : .clear, radius: 1, x: 0, y: 1)
                    .offset(x: isOn ? 18 : 2)
            }
            .frame(width: 36, height: 20)
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .accessibilityValue(isOn ? "On" : "Off")
    }
}

private struct OceanCheckbox: View {
    let isOn: Bool
    let action: () -> Void

    var body: some View {
        Button(action: action) {
            ZStack {
                RoundedRectangle(cornerRadius: 4, style: .continuous)
                    .fill(isOn ? PanelColors.ocean : PanelColors.checkboxFill)
                RoundedRectangle(cornerRadius: 4, style: .continuous)
                    .strokeBorder(isOn ? Color.clear : PanelColors.checkboxBorder, lineWidth: 1)
                if isOn {
                    Image(systemName: "checkmark")
                        .font(.system(size: 8.5, weight: .bold))
                        .foregroundColor(.white)
                }
            }
            .frame(width: 15, height: 15)
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .accessibilityValue(isOn ? "On" : "Off")
    }
}

private struct PanelKeepAwakeView: View {
    let model: PanelKeepAwakeModel
    let actions: PanelKeepAwakeActions

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            HStack(spacing: 8) {
                Text("Keep awake")
                    .font(.system(size: 11.5, weight: .medium))
                    .foregroundColor(PanelColors.sectionTitle)
                Spacer(minLength: 8)
                Text(model.isOn ? "On" : "Off")
                    .font(.system(size: 10.5, weight: .medium))
                    .foregroundColor(model.isOn ? PanelColors.oceanBright : PanelColors.faint)
            }
            VStack(alignment: .leading, spacing: 10) {
                primaryBlock
                remoteRow
                if model.showIdleTimeout {
                    idleTimeoutRow
                }
                bluetoothRow
                if let message = model.message, !message.isEmpty {
                    Text(message)
                        .font(.system(size: 10.5))
                        .foregroundColor(PanelColors.amber)
                        .fixedSize(horizontal: false, vertical: true)
                }
                footerRow
            }
        }
    }

    private var primaryBlock: some View {
        VStack(alignment: .leading, spacing: 2) {
            HStack(spacing: 8) {
                Text("Keep Mac awake")
                    .font(.system(size: 12.5, weight: .medium))
                    .foregroundColor(PanelColors.textStrong)
                Spacer(minLength: 8)
                OceanSwitch(isOn: model.primaryOn, action: actions.togglePrimary)
                    .accessibilityLabel("Keep awake while agents run")
                    .help("Keep Mac awake while agents are running")
            }
            Text(model.primaryCaption)
                .font(.system(size: 10.5))
                .foregroundColor(model.primaryCaptionActive ? PanelColors.oceanBright : PanelColors.secondary)
                .fixedSize(horizontal: false, vertical: true)
            if let warning = model.pendingWarning {
                VStack(alignment: .leading, spacing: 10) {
                    Text(warning)
                        .font(.system(size: 10.5))
                        .foregroundColor(PanelColors.amber)
                        .lineSpacing(2)
                        .fixedSize(horizontal: false, vertical: true)
                    HStack(spacing: 6) {
                        Spacer(minLength: 0)
                        Button(action: actions.cancelPending) {
                            Text("Cancel")
                                .font(.system(size: 11, weight: .medium))
                                .foregroundColor(PanelColors.rowLabel)
                                .padding(.horizontal, 10)
                                .padding(.vertical, 6)
                                .contentShape(Rectangle())
                        }
                        .buttonStyle(.plain)
                        Button(action: actions.confirmPending) {
                            Text("Enable")
                                .font(.system(size: 11, weight: .semibold))
                                .foregroundColor(.white)
                                .padding(.horizontal, 14)
                                .padding(.vertical, 6)
                                .background(
                                    RoundedRectangle(cornerRadius: 8, style: .continuous)
                                        .fill(PanelColors.oceanButton)
                                )
                                .contentShape(Rectangle())
                        }
                        .buttonStyle(.plain)
                    }
                }
                .padding(.top, 6)
            }
        }
    }

    private var remoteRow: some View {
        HStack(spacing: 8) {
            Text("Keep awake for remote access")
                .font(.system(size: 11.5))
                .foregroundColor(PanelColors.rowLabel)
            Spacer(minLength: 8)
            OceanSwitch(isOn: model.remoteOn, action: actions.toggleRemote)
                .accessibilityLabel("Keep awake for remote access")
                .help("Keep Mac awake for remote access")
        }
    }

    private var idleTimeoutRow: some View {
        HStack(spacing: 8) {
            Text("Remote idle timeout")
                .font(.system(size: 11.5))
                .foregroundColor(PanelColors.rowLabel)
            Spacer(minLength: 8)
            HStack(spacing: 5) {
                Menu {
                    ForEach(model.idleTimeoutOptions) { option in
                        Button {
                            actions.selectIdleTimeout(option.minutes)
                        } label: {
                            if option.minutes == selectedMinutes {
                                Label(option.label, systemImage: "checkmark")
                            } else {
                                Text(option.label)
                            }
                        }
                    }
                } label: {
                    Text(model.idleTimeoutLabel)
                        .font(.system(size: 10.5, weight: .medium))
                        .foregroundColor(PanelColors.menuValue)
                }
                .menuStyle(.borderlessButton)
                .menuIndicator(.hidden)
                .fixedSize()
                .accessibilityLabel("Remote idle timeout")
                Image(systemName: "chevron.down")
                    .font(.system(size: 8, weight: .semibold))
                    .foregroundColor(PanelColors.rowLabel)
            }
            .padding(.horizontal, 8)
            .padding(.vertical, 4)
            .background(
                RoundedRectangle(cornerRadius: 8, style: .continuous)
                    .fill(PanelColors.chipFill)
            )
            .overlay(
                RoundedRectangle(cornerRadius: 8, style: .continuous)
                    .strokeBorder(PanelColors.chipBorder, lineWidth: 1)
            )
        }
    }

    private var selectedMinutes: Int? {
        model.idleTimeoutOptions.first(where: { $0.label == model.idleTimeoutLabel })?.minutes
    }

    private var bluetoothRow: some View {
        HStack(spacing: 8) {
            OceanCheckbox(isOn: model.bluetoothOn, action: actions.toggleBluetooth)
                .accessibilityLabel("Turn off Bluetooth when asleep")
            Text("Turn off Bluetooth when asleep")
                .font(.system(size: 11.5))
                .foregroundColor(PanelColors.rowLabel)
            Spacer(minLength: 0)
        }
        .help("Requires Bluetooth permission and AgentWatch to remain running in the menu bar.")
    }

    private var footerRow: some View {
        HStack(spacing: 8) {
            hintView
                .frame(maxWidth: .infinity, alignment: .leading)
            if model.showRestore {
                Button(action: actions.restore) {
                    Text("Restore normal sleep")
                        .font(.system(size: 10.5, weight: .medium))
                        .foregroundColor(PanelColors.oceanBright)
                        .contentShape(Rectangle())
                }
                .buttonStyle(.plain)
                .help("Stop keeping the Mac awake")
            }
        }
    }

    @ViewBuilder
    private var hintView: some View {
        switch model.hint {
        case .text(let text):
            Text(text)
                .font(.system(size: 10.5))
                .foregroundColor(PanelColors.secondary)
                .lineLimit(1)
                .minimumScaleFactor(0.85)
        case .countdown(let prefix, let deadline):
            HStack(spacing: 0) {
                Text(prefix + " ")
                Text(deadline, style: .timer)
            }
            .font(.system(size: 10.5))
            .foregroundColor(PanelColors.secondary)
            .lineLimit(1)
        }
    }
}

private struct PanelFooterView: View {
    let isConnected: Bool
    let onQuit: () -> Void

    var body: some View {
        HStack(spacing: 8) {
            HStack(spacing: 6) {
                Circle()
                    .fill(isConnected ? PanelColors.green : PanelColors.tertiary)
                    .frame(width: 5, height: 5)
                Text(isConnected ? "Connected" : "Offline")
                    .font(.system(size: 10.5))
                    .foregroundColor(PanelColors.tertiary)
            }
            Spacer(minLength: 8)
            Button("Quit", action: onQuit)
                .font(.system(size: 11, weight: .medium))
                .foregroundColor(PanelColors.quitText)
                .buttonStyle(.plain)
                .help("Quit AgentWatch")
        }
    }
}
