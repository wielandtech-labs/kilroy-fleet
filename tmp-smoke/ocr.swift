// SPDX-License-Identifier: AGPL-3.0-or-later
import Foundation
import Vision
let request = VNRecognizeTextRequest()
try VNImageRequestHandler(url: URL(fileURLWithPath: CommandLine.arguments[1])).perform([request])
let lines = (request.results ?? []).compactMap { $0.topCandidates(1).first?.string }
for line in lines { print("RESULT \(line)") }
exit(lines.contains { $0.contains("Connect to your fleet") } ? 0 : 1)
