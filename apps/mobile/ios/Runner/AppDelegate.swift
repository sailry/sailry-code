import Flutter
import UIKit

@main
@objc class AppDelegate: FlutterAppDelegate, FlutterImplicitEngineDelegate {
  override func application(
    _ application: UIApplication,
    didFinishLaunchingWithOptions launchOptions: [UIApplication.LaunchOptionsKey: Any]?
  ) -> Bool {
    preflightNetworkPermission()
    return super.application(application, didFinishLaunchingWithOptions: launchOptions)
  }

  // Triggers iOS's native Wireless Data permission prompt on China Mainland
  // devices, where raw Go sockets alone do not reliably invoke the alert.
  private func preflightNetworkPermission() {
    let isChinaMainland: Bool
    if #available(iOS 16.0, *) {
      isChinaMainland = Locale.current.region?.identifier == "CN"
    } else {
      isChinaMainland = Locale.current.regionCode == "CN"
    }
    guard isChinaMainland else { return }
    guard let url = URL(string: "https://sailry.link.dux.plus") else { return }
    var request = URLRequest(url: url)
    request.httpMethod = "HEAD"
    request.timeoutInterval = 5
    request.cachePolicy = .reloadIgnoringLocalAndRemoteCacheData
    URLSession.shared.dataTask(with: request) { _, _, _ in }.resume()
  }

  func didInitializeImplicitFlutterEngine(_ engineBridge: FlutterImplicitEngineBridge) {
    GeneratedPluginRegistrant.register(with: engineBridge.pluginRegistry)
    if let registrar = engineBridge.pluginRegistry.registrar(forPlugin: "PairingScanner") {
      PairingScanner.register(with: registrar)
    }
  }
}
