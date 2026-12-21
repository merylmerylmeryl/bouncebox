import AVFoundation
import Foundation
import Testing
@testable import BounceboxPlayer

/// Plays a real (silent) file, because the bug these guard against is in the timing:
/// AVPlayer keeps reporting the old position until a seek lands.
@MainActor
struct PlayerSeekTests {
    private func playingModel() async throws -> PlayerModel {
        let url = FileManager.default.temporaryDirectory.appending(path: "silence-\(UUID().uuidString).wav")
        let format = try #require(AVAudioFormat(standardFormatWithSampleRate: 44_100, channels: 2))
        let buffer = try #require(AVAudioPCMBuffer(pcmFormat: format, frameCapacity: 44_100 * 60))
        buffer.frameLength = buffer.frameCapacity
        try AVAudioFile(forWriting: url, settings: format.settings).write(from: buffer)

        let model = PlayerModel()
        model.load(title: "silence", artist: "", url: url)
        model.play()
        for _ in 0..<500 where model.duration == nil || model.elapsed < 0.3 {
            try await Task.sleep(for: .milliseconds(10))
        }
        try #require(model.duration != nil && model.elapsed >= 0.3, "playback didn't start")
        return model
    }

    /// Every position shown for a short while, sampled faster than the screen refreshes.
    private func positionsShown(_ model: PlayerModel) async throws -> [Double] {
        var shown: [Double] = []
        for _ in 0..<150 {
            shown.append(model.displayTime)
            try await Task.sleep(for: .milliseconds(4))
        }
        return shown
    }

    @Test func releasingTheScrubberNeverShowsTheOldPosition() async throws {
        let model = try await playingModel()
        defer { model.pause() }
        for target in [40.0, 10, 50, 5, 30] {
            model.beginScrubbing()
            model.scrubTime = target
            model.endScrubbing()
            let shown = try await positionsShown(model)
            #expect(shown.allSatisfy { $0 >= target - 0.05 && $0 < target + 2 }, "\(target): \(shown.min()!)...\(shown.max()!)")
        }
    }

    @Test func quickSkipsAddUp() async throws {
        let model = try await playingModel()
        defer { model.pause() }
        let start = model.elapsed
        for _ in 0..<4 { model.skip(by: 5) }
        #expect(abs(model.elapsed - (start + 20)) < 1)
    }
}
