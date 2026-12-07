import Foundation

struct PublicEndpointCheckResult: Equatable, Sendable {
    let isReachable: Bool
    let message: String
    let latencyMilliseconds: Int?
}

final class PublicEndpointChecker: @unchecked Sendable {
    private let session: URLSession

    init(session: URLSession = .shared) {
        self.session = session
    }

    func check(publicMCPURL: URL) async -> PublicEndpointCheckResult {
        guard let healthURL = Self.healthURL(from: publicMCPURL) else {
            return PublicEndpointCheckResult(
                isReachable: false,
                message: L10n.text("Invalid public address"),
                latencyMilliseconds: nil
            )
        }

        var request = URLRequest(
            url: healthURL,
            cachePolicy: .reloadIgnoringLocalAndRemoteCacheData,
            timeoutInterval: 8
        )
        request.setValue("application/json", forHTTPHeaderField: "Accept")
        request.setValue("no-cache", forHTTPHeaderField: "Cache-Control")

        let startedAt = Date()
        do {
            let (data, response) = try await session.data(for: request)
            let latency = max(0, Int(Date().timeIntervalSince(startedAt) * 1_000))
            guard let response = response as? HTTPURLResponse else {
                return PublicEndpointCheckResult(
                    isReachable: false,
                    message: L10n.text("The public address did not return an HTTP response"),
                    latencyMilliseconds: latency
                )
            }
            guard response.statusCode == 200 else {
                return PublicEndpointCheckResult(
                    isReachable: false,
                    message: L10n.format("Public address returned HTTP %d", response.statusCode),
                    latencyMilliseconds: latency
                )
            }
            guard let payload = try? JSONDecoder().decode(PublicHealthPayload.self, from: data), payload.ok else {
                return PublicEndpointCheckResult(
                    isReachable: false,
                    message: L10n.text("The public health check returned invalid data"),
                    latencyMilliseconds: latency
                )
            }
            return PublicEndpointCheckResult(
                isReachable: true,
                message: L10n.text("Reachable"),
                latencyMilliseconds: latency
            )
        } catch {
            return PublicEndpointCheckResult(
                isReachable: false,
                message: Self.networkErrorMessage(error),
                latencyMilliseconds: nil
            )
        }
    }

    static func healthURL(from publicMCPURL: URL) -> URL? {
        guard var components = URLComponents(url: publicMCPURL, resolvingAgainstBaseURL: false),
              components.scheme?.lowercased() == "https",
              components.host?.isEmpty == false,
              components.user == nil,
              components.password == nil else {
            return nil
        }
        components.path = "/healthz"
        components.query = nil
        components.fragment = nil
        return components.url
    }

    private static func networkErrorMessage(_ error: Error) -> String {
        guard let urlError = error as? URLError else {
            return error.localizedDescription
        }
        switch urlError.code {
        case .timedOut:
            return L10n.text("Public access timed out")
        case .cannotFindHost, .dnsLookupFailed:
            return L10n.text("Unable to resolve the public domain")
        case .cannotConnectToHost:
            return L10n.text("Unable to connect to the public address")
        case .networkConnectionLost:
            return L10n.text("Public connection was interrupted")
        case .notConnectedToInternet:
            return L10n.text("This Mac is not connected to the network")
        case .cancelled:
            return L10n.text("Check cancelled")
        default:
            return urlError.localizedDescription
        }
    }
}

private struct PublicHealthPayload: Decodable {
    let ok: Bool
}

@MainActor
final class PublicEndpointCheckSession {
    private let checker = PublicEndpointChecker()
    private var pending: Task<Void, Never>?
    private(set) var activeURL: URL?
    private(set) var lastCheckedURL: URL?

    deinit { pending?.cancel() }

    func start(
        _ url: URL,
        automatic: Bool,
        onProgress: @escaping (Int, Int) -> Void,
        onResult: @escaping (PublicEndpointCheckResult) -> Void
    ) -> Bool {
        if automatic, lastCheckedURL == url { return false }
        cancel(clearLastResult: !automatic)
        activeURL = url

        let attempts = automatic ? 3 : 1
        pending = Task { [weak self, checker] in
            for attempt in 1...attempts {
                guard !Task.isCancelled else { return }
                if attempts > 1 { onProgress(attempt, attempts) }
                let result = await checker.check(publicMCPURL: url)
                guard !Task.isCancelled else { return }
                if result.isReachable || attempt == attempts {
                    guard let self, activeURL == url else { return }
                    activeURL = nil
                    pending = nil
                    lastCheckedURL = url
                    onResult(result)
                    return
                }
                try? await Task.sleep(nanoseconds: 1_000_000_000)
            }
        }
        return true
    }

    func cancel(clearLastResult: Bool) {
        pending?.cancel()
        pending = nil
        activeURL = nil
        if clearLastResult { lastCheckedURL = nil }
    }
}
