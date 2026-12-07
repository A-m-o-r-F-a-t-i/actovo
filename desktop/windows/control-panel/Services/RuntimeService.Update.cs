using System.Diagnostics;
using System.IO;
using System.Text;
using System.Text.Json;

namespace Actovo.Workbench;

public sealed partial class RuntimeService
{
    private const string UpdateUiHandoffEnvironment = "ACTOVO_UPDATE_UI_HANDOFF";

    public async Task<UpdateCheckResult> CheckForUpdatesAsync(CancellationToken cancellationToken = default)
    {
        var binaryPath = await ResolveCoreBinaryAsync(cancellationToken);
        var startInfo = CreateRedirectedProcessStartInfo(binaryPath);
        startInfo.ArgumentList.Add("update");
        startInfo.ArgumentList.Add("--check");
        var output = await RunProcessAsync(startInfo, cancellationToken);
        try
        {
            return JsonSerializer.Deserialize<UpdateCheckResult>(output, JsonOptions)
                ?? throw new JsonException(UiText.Get("EmptyUpdateCheckResult"));
        }
        catch (JsonException ex)
        {
            throw new InvalidOperationException(UiText.Get("ParseUpdateCheckFailed"), ex);
        }
    }

    public async Task<string> RunUpdateAsync(
        IProgress<UpdateProgress>? progress,
        CancellationToken cancellationToken = default)
    {
        var binaryPath = await ResolveCoreBinaryAsync(cancellationToken);
        var startInfo = CreateRedirectedProcessStartInfo(binaryPath);
        startInfo.ArgumentList.Add("update");
        startInfo.ArgumentList.Add("--progress-json");
        startInfo.Environment[UpdateUiHandoffEnvironment] = "1";
        return await RunUpdateProcessAsync(startInfo, progress, cancellationToken);
    }

    internal async Task<UpdateTransactionState?> ReadUpdateUiHandoffTransactionAsync(
        CancellationToken cancellationToken = default)
    {
        var transaction = await ReadJsonAsync<UpdateTransactionState>(
            Path.Combine(RuntimeRoot, "update", "transaction.json"),
            cancellationToken);
        if (transaction is null ||
            transaction.SchemaVersion != 1 ||
            !string.Equals(transaction.Platform, "windows", StringComparison.OrdinalIgnoreCase) ||
            string.IsNullOrWhiteSpace(transaction.TransactionId) ||
            transaction.Windows?.ProgressUiHandoff != true)
        {
            return null;
        }

        var acknowledgement = await ReadJsonAsync<UpdateUiHandoffAck>(
            Path.Combine(RuntimeRoot, "update", "ui-handoff-ack.json"),
            cancellationToken);
        if (acknowledgement is not null &&
            acknowledgement.SchemaVersion == 1 &&
            string.Equals(
                acknowledgement.TransactionId,
                transaction.TransactionId,
                StringComparison.OrdinalIgnoreCase))
        {
            return null;
        }

        return transaction.State.ToLowerInvariant() switch
        {
            "staged" or "trial" or "rolling_back" or "committed" or "rolled_back" or "failed" => transaction,
            _ => null
        };
    }

    internal async Task<UpdateTerminalResult?> ReadUpdateTerminalResultAsync(
        string transactionId,
        CancellationToken cancellationToken = default)
    {
        if (string.IsNullOrWhiteSpace(transactionId))
        {
            return null;
        }
        var result = await ReadJsonAsync<UpdateTerminalResult>(
            Path.Combine(RuntimeRoot, "update", "result.json"),
            cancellationToken);
        if (result is null ||
            result.SchemaVersion != 1 ||
            !string.Equals(result.Platform, "windows", StringComparison.OrdinalIgnoreCase) ||
            !string.Equals(result.TransactionId, transactionId, StringComparison.OrdinalIgnoreCase))
        {
            // transaction.json is the durable commit point. result.json is a projection and
            // can legitimately lag it if the machine stops between the two atomic writes.
            // A terminal transaction contains the same fields this UI needs, so fall back to
            // the journal instead of reporting a false four-minute result timeout.
            result = await ReadJsonAsync<UpdateTerminalResult>(
                Path.Combine(RuntimeRoot, "update", "transaction.json"),
                cancellationToken);
        }
        if (result is null ||
            result.SchemaVersion != 1 ||
            !string.Equals(result.Platform, "windows", StringComparison.OrdinalIgnoreCase) ||
            !string.Equals(result.TransactionId, transactionId, StringComparison.OrdinalIgnoreCase))
        {
            return null;
        }
        return result.State.ToLowerInvariant() switch
        {
            "committed" or "rolled_back" or "failed" => result,
            _ => null
        };
    }

    internal async Task AcknowledgeUpdateUiHandoffAsync(
        string transactionId,
        CancellationToken cancellationToken = default)
    {
        if (string.IsNullOrWhiteSpace(transactionId))
        {
            return;
        }

        string? temporaryPath = null;
        try
        {
            var updateDirectory = Path.Combine(RuntimeRoot, "update");
            Directory.CreateDirectory(updateDirectory);
            var acknowledgementPath = Path.Combine(updateDirectory, "ui-handoff-ack.json");
            temporaryPath = acknowledgementPath + $".tmp.{Guid.NewGuid():N}";
            var acknowledgement = new UpdateUiHandoffAck
            {
                TransactionId = transactionId.Trim()
            };
            await File.WriteAllTextAsync(
                temporaryPath,
                JsonSerializer.Serialize(acknowledgement, JsonOptions),
                new UTF8Encoding(false),
                cancellationToken);
            File.Move(temporaryPath, acknowledgementPath, overwrite: true);
        }
        catch (Exception ex) when (ex is IOException or UnauthorizedAccessException)
        {
            // UI acknowledgement is best-effort. If it cannot be persisted, the next Tray launch
            // may show the terminal result again, which is safer than hiding a completed transaction.
        }
        finally
        {
            if (!string.IsNullOrWhiteSpace(temporaryPath))
            {
                try
                {
                    File.Delete(temporaryPath);
                }
                catch (IOException)
                {
                    // The atomic move already succeeded or another cleanup can retry later.
                }
                catch (UnauthorizedAccessException)
                {
                    // Keep the terminal result visible even if best-effort temp cleanup is denied.
                }
            }
        }
    }

    private static async Task<string> RunUpdateProcessAsync(
        ProcessStartInfo startInfo,
        IProgress<UpdateProgress>? progress,
        CancellationToken cancellationToken)
    {
        using var process = Process.Start(startInfo) ?? throw new InvalidOperationException(UiText.Format("ProcessStartFailed", startInfo.FileName));
        var output = new StringBuilder();
        var error = new StringBuilder();
        var outputTask = ReadProcessLinesAsync(process.StandardOutput, output, progress, cancellationToken);
        var errorTask = ReadProcessLinesAsync(process.StandardError, error, null, cancellationToken);

        await Task.WhenAll(process.WaitForExitAsync(cancellationToken), outputTask, errorTask);
        var outputText = output.ToString().Trim();
        var errorText = error.ToString().Trim();
        if (process.ExitCode != 0)
        {
            throw new InvalidOperationException(string.IsNullOrWhiteSpace(errorText) ? outputText : errorText);
        }

        var completedMessage = UiText.Get("UpdateCompleted");
        progress?.Report(new UpdateProgress(100, false, completedMessage));
        return completedMessage;
    }

    private static async Task ReadProcessLinesAsync(
        StreamReader reader,
        StringBuilder buffer,
        IProgress<UpdateProgress>? progress,
        CancellationToken cancellationToken)
    {
        while (await reader.ReadLineAsync(cancellationToken) is { } line)
        {
            buffer.AppendLine(line);
            if (!string.IsNullOrWhiteSpace(line))
            {
                var updateProgress = ParseUpdateProgress(line);
                if (updateProgress is not null)
                {
                    progress?.Report(updateProgress);
                }
            }
        }
    }

    private static UpdateProgress? ParseUpdateProgress(string line)
    {
        UpdateProgressEvent? updateEvent;
        try
        {
            updateEvent = JsonSerializer.Deserialize<UpdateProgressEvent>(line, JsonOptions);
        }
        catch (JsonException)
        {
            return null;
        }
        if (updateEvent is null || updateEvent.SchemaVersion != 1)
        {
            return null;
        }
        if (string.Equals(updateEvent.Type, "completed", StringComparison.Ordinal))
        {
            return new UpdateProgress(100, false, UiText.Get("UpdateCompleted"));
        }
        if (string.Equals(updateEvent.Type, "failed", StringComparison.Ordinal))
        {
            return new UpdateProgress(null, false, string.IsNullOrWhiteSpace(updateEvent.Error) ? UiText.Get("UpdateFailed") : updateEvent.Error);
        }
        if (string.Equals(updateEvent.Stage, "downloading", StringComparison.Ordinal) && updateEvent.Bytes is long bytesRead)
        {
            var totalBytes = updateEvent.TotalBytes.GetValueOrDefault(-1);
            if (totalBytes > 0)
            {
                var percentage = (int)Math.Clamp(bytesRead * 100 / totalBytes, 0, 100);
                return new UpdateProgress(percentage, false, UiText.Format("UpdateDownloadingProgress", FormatBytes(bytesRead), FormatBytes(totalBytes)));
            }
            return new UpdateProgress(null, true, UiText.Format("UpdateDownloadingUnknownSize", FormatBytes(bytesRead)));
        }
        var message = updateEvent.Stage switch
        {
            "checking" => UiText.Get("UpdateStageChecking"),
            "downloading" => UiText.Get("UpdateStageDownloading"),
            "verifying" => UiText.Get("UpdateStageVerifying"),
            "extracting" => UiText.Get("UpdateStageExtracting"),
            "installing" => UiText.Get("UpdateStageInstalling"),
            "updating_skills" => UiText.Get("UpdateStageUpdatingSkills"),
            "restarting" => UiText.Get("UpdateStageRestarting"),
            _ => UiText.Get("PleaseWaitUpdating")
        };
        return new UpdateProgress(null, true, message);
    }

    private static string FormatBytes(long value)
    {
        if (value < 1024) return $"{value} B";
        var kib = value / 1024d;
        if (kib < 1024) return $"{kib:0.0} KiB";
        var mib = kib / 1024d;
        if (mib < 1024) return $"{mib:0.0} MiB";
        return $"{mib / 1024d:0.0} GiB";
    }
}
