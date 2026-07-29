import XCTest
import AppKit
@testable import AgentWatch

final class SleepManagerTests: XCTestCase {
    func testSleepIsPreventedOnlyWhenEnabledAndAnAgentIsActive() {
        XCTAssertFalse(SleepManager.shouldPreventSleep(enabled: false, activeCount: 1))
        XCTAssertFalse(SleepManager.shouldPreventSleep(enabled: true, activeCount: 0))
        XCTAssertTrue(SleepManager.shouldPreventSleep(enabled: true, activeCount: 1))
    }

    func testAuthorizationScriptCompiles() {
        var error: NSDictionary?
        XCTAssertTrue(NSAppleScript(source: SleepManager.authorizationScriptSource)?.compileAndReturnError(&error) == true, "\(String(describing: error))")
    }
}
