import AVFoundation
import Observation
import Speech

@MainActor @Observable
final class Dictation {
    enum Phase { case starting, listening, finishing }

    private(set) var phase = Phase.starting
    private(set) var transcript = ""
    private weak var thread: Conversation?
    private let input: SpeechInput
    private var timeout: Task<Void, Never>?

    init(_ thread: Conversation, input: SpeechInput) {
        self.thread = thread
        self.input = input
    }

    // Recognition revises earlier words. Keep the draft untouched until done.
    var preview: String {
        let text = thread?.draft.text ?? ""
        guard !transcript.isEmpty else { return text }
        let separator = text.last?.isWhitespace == false ? " " : ""
        return text + separator + transcript
    }

    func start() async {
        let allowed = await input.requestAccess()
        guard let thread, !Task.isCancelled else { return }
        guard allowed else {
            thread.error = "Allow Microphone and Speech Recognition for JAgent in Settings to dictate a message."
            return end()
        }
        do {
            phase = .listening
            try input.listen { [weak self] text, final, error in
                guard let self, let thread = self.thread else { return }
                let words = text.trimmingCharacters(in: .whitespacesAndNewlines)
                if !words.isEmpty { self.transcript = words }
                if let error { thread.error = error.localizedDescription }
                if final || error != nil { self.end() }
            }
        } catch {
            thread.error = "Couldn’t start dictation. " + error.localizedDescription
            end()
        }
    }

    func finish() {
        guard phase == .listening else { return }
        phase = .finishing
        // Stop the mic immediately, then allow iOS to refine the last words.
        timeout = Task {
            try? await Task.sleep(for: .seconds(4))
            if !Task.isCancelled { end() }
        }
        input.finishInput()
    }

    func end(discard: Bool = false) {
        guard let thread else { return }
        if !discard && !transcript.isEmpty { thread.draft.text = preview }
        self.thread = nil
        timeout?.cancel()
        input.stop()
        thread.dictation = nil
    }
}

@MainActor
class SpeechInput {
    private let session = AVAudioSession.sharedInstance()
    private var engine: AVAudioEngine?
    private var request: SFSpeechAudioBufferRecognitionRequest?
    private var recognition: SFSpeechRecognitionTask?
    private lazy var recognizer = SFSpeechRecognizer()

    func requestAccess() async -> Bool {
        guard await AVAudioApplication.requestRecordPermission(), !Task.isCancelled else { return false }
        let status = await withCheckedContinuation { continuation in
            SFSpeechRecognizer.requestAuthorization { continuation.resume(returning: $0) }
        }
        return status == .authorized
    }

    func listen(_ receive: @escaping (String, Bool, Error?) -> Void) throws {
        guard let recognizer, recognizer.isAvailable else {
            throw InputError("Speech recognition is unavailable for your language or connection.")
        }
        try session.setCategory(.record, mode: .measurement, options: .allowBluetoothHFP)
        try session.setActive(true)
        let engine = AVAudioEngine()
        self.engine = engine
        let input = engine.inputNode
        let format = input.outputFormat(forBus: 0)
        guard format.sampleRate > 0, format.channelCount > 0 else {
            throw InputError("No microphone is available.")
        }
        let request = SFSpeechAudioBufferRecognitionRequest()
        request.taskHint = .dictation
        request.addsPunctuation = true
        self.request = request
        input.installTap(onBus: 0, bufferSize: 1024, format: format) { buffer, _ in
            request.append(buffer)
        }
        try engine.start()
        recognition = recognizer.recognitionTask(with: request) { result, error in
            Task { @MainActor in
                receive(result?.bestTranscription.formattedString ?? "", result?.isFinal == true, error)
            }
        }
    }

    func finishInput() {
        guard let engine else { return }
        engine.stop()
        if request != nil { engine.inputNode.removeTap(onBus: 0) }
        self.engine = nil
        request?.endAudio()
        try? session.setActive(false, options: .notifyOthersOnDeactivation)
    }

    func stop() {
        finishInput()
        recognition?.cancel()
        recognition = nil
        request = nil
    }

    private struct InputError: LocalizedError {
        let errorDescription: String?
        init(_ message: String) { errorDescription = message }
    }
}
