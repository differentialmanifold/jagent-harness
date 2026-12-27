import AVFoundation
import SwiftUI
import VisionKit

struct PhoneLogin: Decodable {
    let type, origin, claim: String

    static func parse(_ text: String, preset: String) throws -> PhoneLogin {
        guard text.utf8.count <= 2048,
              let qr = try? JSONDecoder().decode(Self.self, from: Data(text.utf8)),
              qr.type == "jagent-login", qr.claim.utf8.count == 47,
              qr.claim.range(of: "^jdp_[a-zA-Z0-9_-]{43}$", options: .regularExpression) != nil,
              qr.origin.hasPrefix("https://"), try Harness.normalizedOrigin(qr.origin) == qr.origin,
              let host = URL(string: qr.origin)?.host,
              !["localhost", "localhost.", "0.0.0.0", "[::1]", "::1"].contains(host),
              !host.hasPrefix("127.") else {
            throw HarnessError(status: 0, code: "INVALID_QR", message: "Scan the sign-in QR code from JAgent on your computer.")
        }
        if !preset.isEmpty, try Harness.normalizedOrigin(preset) != qr.origin {
            throw HarnessError(status: 0, code: "WRONG_SERVER", message: "This QR code is for a different server.")
        }
        return qr
    }
}

struct QRScanner: View {
    let onScan: (String) -> Void
    @State private var scanner: DataScannerViewController?
    @State private var error: String?

    var body: some View {
        VStack(spacing: 20) {
            Text("On your computer, open Settings → Login Sessions → Sign in on iPhone.")
                .multilineTextAlignment(.center)
            if let error {
                ContentUnavailableView("Camera unavailable", systemImage: "camera", description: Text(error))
            } else if let scanner {
                Preview(scanner: scanner)
                    .clipShape(RoundedRectangle(cornerRadius: 24))
                    .task {
                        do { try scanner.startScanning() }
                        catch { self.error = "Close other apps using the camera and try again."; return }
                        defer { scanner.stopScanning() }
                        for await items in scanner.recognizedItems {
                            if case .barcode(let code) = items.first, let value = code.payloadStringValue {
                                onScan(value)
                                return
                            }
                        }
                    }
            } else { ProgressView() }
        }
        .padding(24)
        .task {
            guard DataScannerViewController.isSupported else {
                error = "Use manual sign-in on this device."
                return
            }
            guard await AVCaptureDevice.requestAccess(for: .video), DataScannerViewController.isAvailable else {
                error = "Allow camera access for JAgent in Settings, or sign in manually."
                return
            }
            scanner = DataScannerViewController(recognizedDataTypes: [.barcode(symbologies: [.qr])])
        }
    }

    private struct Preview: UIViewControllerRepresentable {
        let scanner: DataScannerViewController
        func makeUIViewController(context: Context) -> DataScannerViewController { scanner }
        func updateUIViewController(_ controller: DataScannerViewController, context: Context) {}
    }
}
