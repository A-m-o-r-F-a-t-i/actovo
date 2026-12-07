using System.Net.Http;
using System.Net.Http.Headers;
using System.Text;
using System.Text.Json;

namespace Actovo.Workbench;

public sealed partial class RuntimeService
{
    private async Task<T> SendRuntimeApiAsync<T>(
        HttpMethod method,
        string path,
        object? body,
        CancellationToken cancellationToken,
        string? resolvedOrigin = null,
        string? bearerToken = null)
    {
        var origin = resolvedOrigin ?? await ResolveLocalRuntimeOriginAsync(cancellationToken);
        using var request = new HttpRequestMessage(method, origin + path);
        var token = bearerToken ?? ReadBearerToken();
        if (!string.IsNullOrWhiteSpace(token))
        {
            request.Headers.Authorization = new AuthenticationHeaderValue("Bearer", token);
        }
        if (body is not null)
        {
            request.Content = new StringContent(
                JsonSerializer.Serialize(body, JsonOptions),
                Encoding.UTF8,
                "application/json");
        }

        using var response = await _httpClient.SendAsync(request, HttpCompletionOption.ResponseContentRead, cancellationToken);
        var responseBody = await response.Content.ReadAsStringAsync(cancellationToken);
        if (!response.IsSuccessStatusCode)
        {
            throw new InvalidOperationException(RuntimeApiErrorMessage(responseBody, (int)response.StatusCode));
        }
        try
        {
            return JsonSerializer.Deserialize<T>(responseBody, JsonOptions)
                ?? throw new JsonException(UiText.Get("RuntimeApiEmptyResponse"));
        }
        catch (JsonException ex)
        {
            throw new InvalidOperationException(UiText.Get("RuntimeApiInvalidResponse"), ex);
        }
    }

    private async Task<string> ResolveLocalRuntimeOriginAsync(CancellationToken cancellationToken)
    {
        var manifest = await ReadRuntimeManifestAsync(cancellationToken) ?? new RuntimeManifest();
        var manifestPort = manifest.ListenPort is >= 1 and <= 65535 ? manifest.ListenPort : 8765;
        var settings = await ReadJsonAsync<ControlPanelSettings>(SettingsPath, cancellationToken);
        var port = settings?.Port is >= 1 and <= 65535 ? settings.Port : manifestPort;
        return $"http://127.0.0.1:{port}";
    }

    private static string RuntimeApiErrorMessage(string body, int statusCode)
    {
        try
        {
            using var document = JsonDocument.Parse(body);
            var root = document.RootElement;
            if (root.TryGetProperty("error", out var error))
            {
                if (error.ValueKind == JsonValueKind.String && !string.IsNullOrWhiteSpace(error.GetString()))
                {
                    return error.GetString()!;
                }
                if (error.ValueKind == JsonValueKind.Object &&
                    error.TryGetProperty("message", out var errorMessage) &&
                    !string.IsNullOrWhiteSpace(errorMessage.GetString()))
                {
                    return errorMessage.GetString()!;
                }
            }
            if (root.TryGetProperty("message", out var message) && !string.IsNullOrWhiteSpace(message.GetString()))
            {
                return message.GetString()!;
            }
        }
        catch (JsonException)
        {
        }
        return UiText.Format("RuntimeApiRequestFailed", statusCode);
    }
}
