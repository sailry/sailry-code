import Darwin
import Flutter
import UIKit
import XCTest

final class RunnerTests: XCTestCase {

  func testExportedSailryFFISymbolsAreResolvable() {
    let handle = UnsafeMutableRawPointer(bitPattern: -2) // RTLD_DEFAULT
    let symbols = [
      "sailry_open",
      "sailry_invoke",
      "sailry_subscribe",
      "sailry_cancel",
      "sailry_free",
      "sailry_close",
    ]
    for name in symbols {
      XCTAssertNotNil(dlsym(handle, name), "dlsym(RTLD_DEFAULT, \(name)) returned nil")
    }
  }

}
