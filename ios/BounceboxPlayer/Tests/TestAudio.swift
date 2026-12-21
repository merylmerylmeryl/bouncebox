import AVFoundation

enum TestAudio {
    /// A real AAC file, like the Mac's.
    static func silence(seconds: Double) throws -> URL {
        let url = FileManager.default.temporaryDirectory.appending(path: "silence-\(UUID().uuidString).m4a")
        let file = try AVAudioFile(forWriting: url, settings: [
            AVFormatIDKey: kAudioFormatMPEG4AAC, AVSampleRateKey: 44_100, AVNumberOfChannelsKey: 1,
        ])
        let frames = AVAudioFrameCount(44_100 * seconds)
        let buffer = AVAudioPCMBuffer(pcmFormat: file.processingFormat, frameCapacity: frames)!
        buffer.frameLength = frames
        try file.write(from: buffer)
        file.close()
        return url
    }
}
