import XCTest
@testable import AgentWatch

final class AgentSessionTests: XCTestCase {
    func testCompletionAnimationUsesTheTurnOutcome() {
        let events: [(state: String, source: String, successful: Bool)] = [
            ("idle", "hermes-plugin", true),
            ("idle", "hermes-plugin-unfinished", false),
            ("failed", "hermes-plugin", false),
            ("orphaned", "hermes-plugin", false),
            ("permission_required", "hermes-plugin", false),
            ("idle", "legacy-event", false),
            ("idle", "opencode-plugin", true),
            ("idle", "opencode-events", true),
            ("idle", "opencode-events-unfinished", false),
            ("completed", "process-lifecycle", true),
        ]
        for event in events {
            let session = AgentSession(sessionID: "test", agent: "test", state: event.state,
                                       sequence: 1, confidence: 1, summary: nil, source: event.source)
            XCTAssertEqual(session.isSuccessfulCompletion, event.successful, "\(event.state), \(event.source)")
        }
    }
}
