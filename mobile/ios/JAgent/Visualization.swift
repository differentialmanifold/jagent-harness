import SwiftUI
import WebKit

struct Visualization: View {
    let source: String
    @State private var chart = VisualizationSession()
    @State private var expanded = false
    @State private var sharing: DownloadedFile?
    @State private var exporting = false

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            VisualizationFrame(source: source, chart: chart)
                .frame(height: expanded ? chart.height : min(chart.height, 400))
            HStack {
                Button("Export PNG", systemImage: "square.and.arrow.up") {
                    exporting = true
                    Task {
                        defer { exporting = false }
                        do { sharing = try await chart.export() }
                        catch { chart.error = "Couldn’t export this visualization." }
                    }
                }.disabled(!chart.ready || exporting)
                if chart.height > 400 {
                    Spacer()
                    Button(expanded ? "Collapse" : "Expand") { expanded.toggle() }
                }
            }.font(.callout).buttonStyle(.bordered)
            if let error = chart.error { Text(error).font(.footnote).foregroundStyle(.secondary) }
        }
        .sheet(item: $sharing) { FileShareSheet(file: $0) }
    }
}

private struct VisualizationFrame: UIViewRepresentable {
    let source: String
    let chart: VisualizationSession
    @Environment(\.colorScheme) private var scheme

    func makeUIView(context: Context) -> WKWebView { chart.load(source, dark: scheme == .dark) }
    func updateUIView(_ view: WKWebView, context: Context) { chart.setDarkMode(scheme == .dark) }
}

@MainActor @Observable
final class VisualizationSession: NSObject, WKNavigationDelegate, WKUIDelegate, WKScriptMessageHandler {
    private static let page = Bundle.main.url(forResource: "visualization", withExtension: "html")
        .flatMap { try? String(contentsOf: $0, encoding: .utf8) }
    @ObservationIgnored private weak var view: WKWebView?
    @ObservationIgnored private var source = ""
    @ObservationIgnored private var dark = false
    private(set) var ready = false
    private(set) var height: CGFloat = 260
    var error: String?

    func load(_ source: String, dark: Bool) -> WKWebView {
        self.source = source
        self.dark = dark
        let config = WKWebViewConfiguration()
        config.websiteDataStore = .nonPersistent()
        // Only the isolated main-frame observer has a native message handler.
        let heightObserver = WKUserScript(source: """
            new ResizeObserver(() => window.webkit.messageHandlers.height.postMessage(document.body.offsetHeight))
                .observe(document.body)
            """, injectionTime: .atDocumentEnd, forMainFrameOnly: true, in: .defaultClient)
        config.userContentController.addUserScript(heightObserver)
        config.userContentController.add(self, contentWorld: .defaultClient, name: "height")
        let web = WKWebView(frame: .zero, configuration: config)
        web.navigationDelegate = self
        web.uiDelegate = self
        web.isOpaque = false
        web.allowsLinkPreview = false
        web.scrollView.bounces = false
        view = web
        // Only the bundled host gets a main frame. Give it no file or server origin.
        if let page = Self.page { web.loadHTMLString(page, baseURL: nil) }
        else { error = "Visualization unavailable." }
        return web
    }

    func webView(_ webView: WKWebView, decidePolicyFor action: WKNavigationAction) async -> WKNavigationActionPolicy {
        guard let target = action.targetFrame else { return .cancel }
        let url = action.request.url?.absoluteString
        let allowed = target.isMainFrame ? !ready && url == "about:blank" : url == "about:srcdoc"
        return allowed ? .allow : .cancel
    }

    func webView(_ webView: WKWebView, didFinish navigation: WKNavigation!) {
        // The host puts the reply in its sandboxed iframe. Never interpolate it into JavaScript.
        webView.callAsyncJavaScript("return window.renderVisualization(source, dark)",
                                    arguments: ["source": source, "dark": dark], in: nil, in: .page) { result in
            switch result {
            case .success: self.ready = true
            case .failure: self.error = "Couldn’t render this visualization."
            }
        }
    }

    func userContentController(_ controller: WKUserContentController, didReceive message: WKScriptMessage) {
        guard message.frameInfo.isMainFrame, let value = message.body as? Double, value.isFinite else { return }
        height = min(max(ceil(value), 60), 1600)
    }

    func setDarkMode(_ enabled: Bool) {
        guard dark != enabled else { return }
        dark = enabled
        if ready { view?.callAsyncJavaScript("window.setDarkMode(dark)", arguments: ["dark": enabled], in: nil, in: .page) }
    }

    func export() async throws -> DownloadedFile {
        error = nil
        let prefix = "data:image/png;base64,"
        guard ready, let view,
              let value = try await view.callAsyncJavaScript("return await window.exportVisualization()", contentWorld: .page) as? String,
              value.hasPrefix(prefix), value.utf8.count <= 16 * 1024 * 1024,
              let bytes = Data(base64Encoded: String(value.dropFirst(prefix.count))),
              bytes.starts(with: [137, 80, 78, 71, 13, 10, 26, 10]) else { throw URLError(.cannotDecodeContentData) }
        return try DownloadedFile(chartPNG: bytes)
    }

    @available(iOS 18.4, *)
    func webView(_ webView: WKWebView, runOpenPanelWith parameters: WKOpenPanelParameters,
                 initiatedByFrame frame: WKFrameInfo, completionHandler: @escaping ([URL]?) -> Void) {
        completionHandler(nil)
    }
}
