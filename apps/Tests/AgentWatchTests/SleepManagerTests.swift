import XCTest
import AppKit
@testable import AgentWatch

final class SleepManagerTests: XCTestCase {
    func testSleepIsPreventedOnlyWhenEnabledAndAnAgentIsActive() {
        XCTAssertFalse(SleepManager.shouldPreventSleep(enabled: false, activeCount: 1))
        XCTAssertFalse(SleepManager.shouldPreventSleep(enabled: true, activeCount: 0))
        XCTAssertTrue(SleepManager.shouldPreventSleep(enabled: true, activeCount: 1))
    }

    func testIdleTimeoutStartsImmediatelyAndDoesNotResetOnIdleUpdates() {
        let now = Date(timeIntervalSince1970: 100)
        let idle = RemoteAwakeState.agentsActive.updated(activeCount: 0, now: now, timeout: 60)

        XCTAssertEqual(idle.deadline(timeout: 60), now.addingTimeInterval(60))
        XCTAssertEqual(idle.updated(activeCount: 0, now: now.addingTimeInterval(59), timeout: 60), idle)
        XCTAssertEqual(idle.updated(activeCount: 0, now: now.addingTimeInterval(60), timeout: 60), .off)
    }

    func testActivityRestartsTheFullTimeoutOnlyAfterAllAgentsBecomeIdle() {
        let now = Date(timeIntervalSince1970: 100)
        let initial = RemoteAwakeState.idle(since: now)
        let resumed = initial.updated(activeCount: 2, now: now.addingTimeInterval(59), timeout: 60)
        let oneLeft = resumed.updated(activeCount: 1, now: now.addingTimeInterval(100), timeout: 60)
        let idleAgain = oneLeft.updated(activeCount: 0, now: now.addingTimeInterval(110), timeout: 60)

        XCTAssertEqual(resumed, .agentsActive)
        XCTAssertNil(oneLeft.deadline(timeout: 60))
        XCTAssertEqual(idleAgain.deadline(timeout: 60), now.addingTimeInterval(170))
    }

    func testExpiredRemoteModeStaysOffWhenAnAgentStarts() {
        let now = Date(timeIntervalSince1970: 100)
        let idle = RemoteAwakeState.idle(since: now)
        let expired = idle.updated(activeCount: 1, now: now.addingTimeInterval(60), timeout: 60)

        XCTAssertEqual(expired, .off)
        XCTAssertEqual(expired.updated(activeCount: 1, now: now.addingTimeInterval(61), timeout: 60), .off)
    }

    func testAuthorizationScriptCompiles() {
        var error: NSDictionary?
        XCTAssertTrue(NSAppleScript(source: SleepManager.authorizationScriptSource)?.compileAndReturnError(&error) == true, "\(String(describing: error))")
    }
}
