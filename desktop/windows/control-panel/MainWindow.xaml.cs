using System.ComponentModel;
using System.IO;
using System.Text.Json;
using System.Windows;
using System.Windows.Controls;
using System.Windows.Input;
using System.Windows.Media;
using Application = System.Windows.Application;
using Brushes = System.Windows.Media.Brushes;
using Button = System.Windows.Controls.Button;
using CheckBox = System.Windows.Controls.CheckBox;
using Clipboard = System.Windows.Clipboard;
using Color = System.Windows.Media.Color;
using HorizontalAlignment = System.Windows.HorizontalAlignment;
using MessageBox = System.Windows.MessageBox;
using Orientation = System.Windows.Controls.Orientation;
using TextBox = System.Windows.Controls.TextBox;
using Forms = System.Windows.Forms;

namespace Actovo.Workbench;

public partial class MainWindow : Window
{

    private readonly RuntimeService _runtime;
    private readonly SemaphoreSlim _refreshGate = new(1, 1);
    private readonly Dictionary<PasswordBox, Stack<string>> _passwordHistory = new();
    private RuntimeSnapshot? _snapshot;
    private string _bearerToken = "";
    private string _oauthPassword = "";
    private bool _showBearer;
    private bool _showOAuth;
    private bool _updatingUi;
    private bool _settingsLoaded;
    private bool _settingsSaving;
    private string _lastAutoTestOrigin = "";
    private DateTimeOffset _lastAutoTestAt = DateTimeOffset.MinValue;

    public MainWindow(RuntimeService runtime)
    {
        _runtime = runtime;
        DesktopTheme.Initialize(runtime.RuntimeRoot);
        InitializeComponent();
        _updatingUi = true;
        SelectUiLanguage(UiText.ReadPreference());
        _updatingUi = false;
        Closing += MainWindow_Closing;
    }

    internal void CloseForReplacement()
    {
        Closing -= MainWindow_Closing;
        Close();
    }

    internal void SelectPage(string page)
    {
        if (MainPages.Items.OfType<TabItem>().FirstOrDefault(tab => Equals(tab.Tag, page)) is { } item)
            MainPages.SelectedItem = item;
    }

    public async Task RefreshAsync()
    {
        if (!await _refreshGate.WaitAsync(0))
        {
            return;
        }

        // Inventory does not depend on the service status probe.
        var capabilitiesTask = RefreshCapabilitiesAsync(showErrors: false);
        var revision = _accessRevision;
        try
        {
            FooterStatusText.Text = UiText.Get("Refreshing");
            var snapshot = await Task.Run(() => _runtime.GetSnapshotAsync());
            if (revision != _accessRevision) return;
            if (_snapshot?.PublicOrigin != snapshot.PublicOrigin || _snapshot?.TunnelMode != snapshot.TunnelMode)
            {
                InvalidateAccessChecks();
            }
            _snapshot = snapshot;
            _bearerToken = _runtime.ReadBearerToken();
            _oauthPassword = _runtime.ReadOAuthPassword();
            ApplySnapshot(snapshot);
            await capabilitiesTask;
            if (!snapshot.Healthy) await RefreshCapabilitiesAsync(false, showErrors: false);
            FooterStatusText.Text = UiText.Format("LastRefresh", snapshot.CheckedAt);
            await RefreshActivitySummaryAsync();
            await AutoTestPublicAsync(snapshot);
        }
        catch (Exception ex)
        {
            FooterStatusText.Text = ex.Message;
            HeaderStatusText.Text = UiText.Get("StatusReadFailed");
            StatusDot.SetResourceReference(System.Windows.Shapes.Shape.FillProperty, "DangerBrush");
        }
        finally
        {
            await capabilitiesTask;
            _refreshGate.Release();
        }
    }

    private void ApplySnapshot(RuntimeSnapshot snapshot)
    {
        _updatingUi = true;
        try
        {
            HeaderStatusText.Text = snapshot.Healthy ? UiText.Get("RunningNormally") : snapshot.CoreRunning ? UiText.Get("RunningHealthFailed") : UiText.Get("Stopped");
            StatusDot.SetResourceReference(System.Windows.Shapes.Shape.FillProperty, snapshot.Healthy ? "SuccessBrush" : snapshot.CoreRunning ? "WarningBrush" : "SecondaryText");

            ServiceStatusText.Text = snapshot.CoreRunning ? UiText.Get("Running") : UiText.Get("Stopped");
            HealthStatusText.Text = snapshot.Healthy ? UiText.Get("Healthy") : UiText.Get("Unavailable");
            VersionText.Text = string.IsNullOrWhiteSpace(snapshot.Version) ? UiText.Get("Unknown") : snapshot.Version;
            LocalMcpTextBox.Text = snapshot.LocalMcpUrl;
            PublicMcpTextBox.Text = _tunnelChangeInProgress && SelectedTunnelMode() == "quick" ? "" : snapshot.PublicMcpUrl;
            UpdateCredentialText();

            if (!_tunnelSelectionDirty && !_tunnelChangeInProgress)
            {
                LocalModeRadio.IsChecked = string.Equals(snapshot.TunnelMode, "none", StringComparison.OrdinalIgnoreCase);
                QuickModeRadio.IsChecked = string.Equals(snapshot.TunnelMode, "quick", StringComparison.OrdinalIgnoreCase);
                NamedModeRadio.IsChecked = string.Equals(snapshot.TunnelMode, "named", StringComparison.OrdinalIgnoreCase);
                TailscaleModeRadio.IsChecked = string.Equals(snapshot.TunnelMode, "funnel", StringComparison.OrdinalIgnoreCase);
            }
            if (snapshot.Tailscale is not null) ApplyTailscaleStatus(snapshot.Tailscale);
            if (!_namedDraftDirty && !ServerUrlTextBox.IsKeyboardFocusWithin &&
                (string.Equals(snapshot.TunnelMode, "named", StringComparison.OrdinalIgnoreCase) || string.IsNullOrWhiteSpace(ServerUrlTextBox.Text)))
            {
                ServerUrlTextBox.Text = string.Equals(snapshot.TunnelMode, "named", StringComparison.OrdinalIgnoreCase)
                    ? snapshot.PublicOrigin
                    : snapshot.SavedNamedOrigin;
            }
            TunnelTokenStoredText.Text = snapshot.TunnelTokenStored ? UiText.Get("TunnelTokenSaved") : UiText.Get("TunnelTokenMissing");
            ElevatedCoreCheckBox.IsChecked = string.Equals(snapshot.Manifest.PrivilegeMode, "elevated", StringComparison.OrdinalIgnoreCase);
            CoreStartupCheckBox.IsChecked = snapshot.CoreStartupEnabled;
            TrayStartupCheckBox.IsChecked = snapshot.TrayStartupEnabled;

            if (!_settingsLoaded)
            {
                PortTextBox.Text = snapshot.Settings.Port.ToString();
                SelectLogLevel(snapshot.Settings.LogLevel);
                McpAppsEnabledCheckBox.IsChecked = snapshot.Settings.McpAppsEnabled;
                AcpEnabledCheckBox.IsChecked = snapshot.Settings.AcpEnabled;
                _acpProfiles = snapshot.Settings.AcpProfiles.Select(CloneAcpProfile).ToList();
                _acpDefaultProfile = snapshot.Settings.AcpDefaultProfile;
                RefreshAcpProfileOverview();
                _settingsLoaded = true;
                SaveSettingsButton.IsEnabled = !_settingsSaving;
                SaveAgentsButton.IsEnabled = !_settingsSaving;
            }

            UpdateTunnelModeUi();
        }
        finally
        {
            _updatingUi = false;
        }
    }

    private async Task AutoTestPublicAsync(RuntimeSnapshot snapshot)
    {
        if (_tunnelChangeInProgress) return;
        if (snapshot.Tailscale is { Ready: false } tailscale)
        {
            PublicTestStatusText.Text = tailscale.Diagnostic;
            return;
        }
        if (string.IsNullOrWhiteSpace(snapshot.PublicOrigin))
        {
            PublicTestStatusText.Text = snapshot.TunnelMode == "quick" ? UiText.Get("WaitingTemporaryAddress") : UiText.Get("PublicAddressNotConfigured");
            return;
        }

        var now = DateTimeOffset.UtcNow;
        if (string.Equals(snapshot.PublicOrigin, _lastAutoTestOrigin, StringComparison.OrdinalIgnoreCase) &&
            now - _lastAutoTestAt < TimeSpan.FromSeconds(15))
        {
            return;
        }

        _lastAutoTestOrigin = snapshot.PublicOrigin;
        _lastAutoTestAt = now;
        PublicTestStatusText.Text = UiText.Get("AutoDetectingPublicAddress");
        var revision = _accessRevision;
        var result = await _runtime.TestUrlAsync(snapshot.PublicOrigin);
        if (revision == _accessRevision && _snapshot?.PublicOrigin == snapshot.PublicOrigin)
            PublicTestStatusText.Text = result.Message;
    }

    private async Task<bool> ExecuteActionAsync(string pendingText, Func<Task> action, TextBlock? statusTarget = null)
    {
        statusTarget ??= FooterStatusText;
        statusTarget.Text = pendingText;
        try
        {
            await action();
            statusTarget.Text = UiText.Get("OperationCompleted");
            await RefreshAsync();
            return true;
        }
        catch (Exception ex)
        {
            statusTarget.Text = ex.Message;
            MessageBox.Show(this, ex.Message, "ACTOVO Workbench", MessageBoxButton.OK, MessageBoxImage.Error);
            return false;
        }
    }

    private Task RunCoreActionAsync(string action, string pendingText) =>
        ExecuteActionAsync(pendingText, () => _runtime.RunActionAsync(action));

    private async void StartButton_Click(object sender, RoutedEventArgs e) => await RunCoreActionAsync("start", UiText.Get("Starting"));
    private async void StopButton_Click(object sender, RoutedEventArgs e) => await RunCoreActionAsync("stop", UiText.Get("Stopping"));
    private async void RestartButton_Click(object sender, RoutedEventArgs e) => await RunCoreActionAsync("restart", UiText.Get("Restarting"));

    private async void UpdateButton_Click(object sender, RoutedEventArgs e) =>
        await ((App)Application.Current).CheckForUpdatesAsync(this);

    public void SetUpdateState(bool inProgress, string? status = null)
    {
        UpdateButton.IsEnabled = !inProgress;
        if (!string.IsNullOrWhiteSpace(status))
        {
            FooterStatusText.Text = status;
        }
    }

    public void SetUpdateStatus(string status) => FooterStatusText.Text = status;

    private async void RefreshButton_Click(object sender, RoutedEventArgs e)
    {
        await RefreshAsync();
    }

    private void ToggleBearerButton_Click(object sender, RoutedEventArgs e)
    {
        _showBearer = !_showBearer;
        UpdateCredentialText();
    }

    private void ToggleOAuthButton_Click(object sender, RoutedEventArgs e)
    {
        _showOAuth = !_showOAuth;
        UpdateCredentialText();
    }

    private void UpdateCredentialText()
    {
        BearerTokenTextBox.Text = _showBearer ? _bearerToken : MaskSecret(_bearerToken);
        OAuthPasswordTextBox.Text = _showOAuth ? _oauthPassword : MaskSecret(_oauthPassword);
        ToggleBearerButton.Content = _showBearer ? UiText.Get("Hide") : UiText.Get("Show");
        ToggleOAuthButton.Content = _showOAuth ? UiText.Get("Hide") : UiText.Get("Show");
    }

    private static string MaskSecret(string value) => string.IsNullOrEmpty(value) ? UiText.Get("NotConfigured") : new string('●', Math.Clamp(value.Length, 8, 32));

    private async void TestPublicButton_Click(object sender, RoutedEventArgs e)
    {
        if (_tunnelChangeInProgress) return;
        var revision = _accessRevision;
        var origin = _snapshot?.PublicOrigin ?? "";
        if (string.IsNullOrWhiteSpace(origin))
        {
            PublicTestStatusText.Text = UiText.Get("CurrentNoPublicAddress");
            return;
        }
        PublicTestStatusText.Text = UiText.Get("Testing");
        var result = await _runtime.TestUrlAsync(origin);
        if (revision == _accessRevision && _snapshot?.PublicOrigin == origin)
            PublicTestStatusText.Text = result.Message;
    }

    private void TunnelModeRadio_Checked(object sender, RoutedEventArgs e)
    {
        if (!_updatingUi)
        {
            _tunnelSelectionDirty = true;
            _accessApplyFailed = false;
            InvalidateAccessChecks();
            UpdateTunnelModeUi();
            if (TailscaleModeRadio.IsChecked == true) _ = RefreshTailscalePanelAsync(false);
        }
    }

    private void UpdateTunnelModeUi()
    {
        if (ApplyAccessButton is null) return;
        var mode = SelectedTunnelMode();
        var available = !_tunnelChangeInProgress;
        NamedTunnelGroup.Visibility = mode == "named" ? Visibility.Visible : Visibility.Collapsed;
        NamedTunnelGroup.IsEnabled = available;
        TailscaleGroup.Visibility = mode == "funnel" ? Visibility.Visible : Visibility.Collapsed;
        LocalAccessGroup.Visibility = mode == "none" ? Visibility.Visible : Visibility.Collapsed;
        QuickAccessGroup.Visibility = mode == "quick" ? Visibility.Visible : Visibility.Collapsed;
        LocalAccessAddress.Text = _snapshot?.LocalMcpUrl ?? UiText.Get("NotConfigured");
        QuickAccessAddress.Text = _tunnelChangeInProgress ? "" : _snapshot?.TunnelMode == "quick" ? _snapshot.PublicMcpUrl : UiText.Get("AccessNotApplied");
        foreach (var radio in new[] { LocalModeRadio, QuickModeRadio, NamedModeRadio, TailscaleModeRadio }) radio.IsEnabled = available;
        RegenerateQuickButton.IsEnabled = available && mode == "quick" && _snapshot?.TunnelMode == "quick";
        RegenerateQuickButton.Visibility = mode == "quick" ? Visibility.Visible : Visibility.Collapsed;
        ApplyAccessButton.IsEnabled = available;
        ApplyAccessButton.Content = UiText.Get(mode == "funnel" ? "EnableAndCheck" : mode == "named" ? "SaveAndApply" : "ApplyAccessMode");
        TailscaleDetectButton.IsEnabled = available && !_tailscalePanelRefreshing;
        TailscaleStopButton.IsEnabled = available && _snapshot?.TunnelMode == "funnel";
        EffectiveAccessText.Text = UiText.Format("EffectiveAccess", _snapshot is null ? UiText.Get("Unknown") : PublicAccessName(_snapshot.TunnelMode));
        AccessDraftText.Text = _tunnelChangeInProgress ? UiText.Get("SwitchingPublicAccess")
            : _accessApplyFailed ? UiText.Get("AccessApplyFailedDraftKept")
            : _tunnelSelectionDirty || (mode == "named" && _namedDraftDirty)
                ? UiText.Format("AccessDraftPending", PublicAccessName(mode)) : UiText.Get("AccessDraftCurrent");
    }

    private string SelectedTunnelMode()
    {
        if (TailscaleModeRadio.IsChecked == true) return "funnel";
        if (QuickModeRadio.IsChecked == true)
        {
            return "quick";
        }
        if (NamedModeRadio.IsChecked == true)
        {
            return "named";
        }
        return "none";
    }

    private async void ApplyTunnelModeButton_Click(object sender, RoutedEventArgs e)
    {
        await ApplySelectedPublicAccessAsync();
    }

    private async void RegenerateQuickButton_Click(object sender, RoutedEventArgs e)
    {
        if (_tunnelChangeInProgress || SelectedTunnelMode() != "quick" || _snapshot?.TunnelMode != "quick") return;
        _tunnelChangeInProgress = true;
        InvalidateAccessChecks();
        UpdateTunnelModeUi();
        PublicMcpTextBox.Text = "";
        QuickAccessAddress.Text = "";
        PublicTestStatusText.Text = UiText.Get("OldAddressHidden");
        try
        {
            var success = await ExecuteActionAsync(UiText.Get("GeneratingTemporaryAddress"),
                () => _runtime.RegenerateQuickTunnelAsync(), TunnelActionStatusText);
            _accessApplyFailed = !success;
        }
        finally { _tunnelChangeInProgress = false; UpdateTunnelModeUi(); }
        await RefreshAsync();
    }

    private async void LanguageComboBox_SelectionChanged(object sender, SelectionChangedEventArgs e)
    {
        if (_updatingUi || Application.Current is not App app)
        {
            return;
        }

        var preference = SelectedUiLanguage();
        if (preference == UiText.ReadPreference())
        {
            return;
        }

        var confirm = MessageBox.Show(
            this,
            UiText.Get("LanguageChangeDiscardWarning"),
            "ACTOVO Workbench",
            MessageBoxButton.YesNo,
            MessageBoxImage.Warning);
        if (confirm != MessageBoxResult.Yes)
        {
            _updatingUi = true;
            SelectUiLanguage(UiText.ReadPreference());
            _updatingUi = false;
            return;
        }

        try
        {
            await app.ApplyLanguagePreferenceAsync(preference);
        }
        catch (Exception ex)
        {
            _updatingUi = true;
            SelectUiLanguage(UiText.ReadPreference());
            _updatingUi = false;
            SettingsStatusText.Text = UiText.Format("LanguageChangeFailed", ex.Message);
            MessageBox.Show(this, SettingsStatusText.Text, "ACTOVO Workbench", MessageBoxButton.OK, MessageBoxImage.Error);
        }
    }

    private void SelectUiLanguage(string preference)
    {
        foreach (var item in LanguageComboBox.Items.OfType<ComboBoxItem>())
        {
            if (string.Equals(item.Tag?.ToString(), preference, StringComparison.Ordinal))
            {
                LanguageComboBox.SelectedItem = item;
                return;
            }
        }
        LanguageComboBox.SelectedIndex = 0;
    }

    private string SelectedUiLanguage() =>
        (LanguageComboBox.SelectedItem as ComboBoxItem)?.Tag?.ToString() ?? UiText.SystemPreference;

    private async void SaveSettingsButton_Click(object sender, RoutedEventArgs e)
    {
        if (_settingsSaving || !_settingsLoaded) return;
        if (!int.TryParse(PortTextBox.Text.Trim(), out var port) || port is < 1 or > 65535)
        {
            MessageBox.Show(this, UiText.Get("PortInvalid"), "ACTOVO Workbench", MessageBoxButton.OK, MessageBoxImage.Warning);
            return;
        }

        var settings = new ControlPanelSettings
        {
            Port = port,
            LogLevel = SelectedLogLevel(),
            OAuthAccessTokenTtl = _snapshot?.Settings.OAuthAccessTokenTtl ?? "",
            McpAppsEnabled = McpAppsEnabledCheckBox.IsChecked == true,
            AcpProfiles = _acpProfiles.Select(CloneAcpProfile).ToList(),
            AcpDefaultProfile = _acpDefaultProfile
        };
        await ExecuteActionAsync(
            UiText.Get("SavingAndRestarting"),
            () => SaveSettingsSnapshotAsync(settings, () => _runtime.SaveSettingsAsync(settings)),
            SettingsStatusText);
    }

    internal async Task SaveSettingsSnapshotAsync(ControlPanelSettings settings, Func<Task> persist)
    {
        if (_settingsSaving) throw new InvalidOperationException("设置正在保存，请勿重复提交。");
        _settingsSaving = true;
        SettingsEditorPanel.IsEnabled = false;
        ExtensionAgents.IsEnabled = false;
        AcpAddCustomProfileButton.IsEnabled = false;
        AcpEnabledCheckBox.IsEnabled = false;
        AcpDefaultProfileComboBox.IsEnabled = false;
        SaveSettingsButton.IsEnabled = false;
        SaveAgentsButton.IsEnabled = false;
        try
        {
            await persist();
            var updating = _updatingUi;
            _updatingUi = true;
            try
            {
                _acpProfiles = settings.AcpProfiles.Select(CloneAcpProfile).ToList();
                _acpDefaultProfile = settings.AcpDefaultProfile;
                RefreshAcpProfileOverview();
            }
            finally { _updatingUi = updating; }
        }
        finally
        {
            _settingsSaving = false;
            SettingsEditorPanel.IsEnabled = true;
            ExtensionAgents.IsEnabled = true;
            AcpAddCustomProfileButton.IsEnabled = true;
            AcpEnabledCheckBox.IsEnabled = true;
            AcpDefaultProfileComboBox.IsEnabled = AcpDefaultProfileComboBox.Items.Count > 0;
            SaveSettingsButton.IsEnabled = _settingsLoaded;
            SaveAgentsButton.IsEnabled = _settingsLoaded;
        }
    }

    private async void ElevatedCoreCheckBox_Click(object sender, RoutedEventArgs e)
    {
        if (_updatingUi)
        {
            return;
        }

        var elevated = ElevatedCoreCheckBox.IsChecked == true;
        ElevatedCoreCheckBox.IsEnabled = false;
        SettingsStatusText.Text = elevated ? UiText.Get("SwitchingAdmin") : UiText.Get("SwitchingStandard");
        try
        {
            await _runtime.SetPrivilegeModeAsync(elevated);
            SettingsStatusText.Text = elevated ? UiText.Get("SwitchedAdmin") : UiText.Get("SwitchedStandard");
        }
        catch (Exception ex)
        {
            SettingsStatusText.Text = ex.Message;
            MessageBox.Show(this, ex.Message, "ACTOVO Workbench", MessageBoxButton.OK, MessageBoxImage.Error);
        }
        finally
        {
            ElevatedCoreCheckBox.IsEnabled = true;
            await RefreshAsync();
        }
    }

    private async void CoreStartupCheckBox_Click(object sender, RoutedEventArgs e)
    {
        if (_updatingUi)
        {
            return;
        }
        await ExecuteActionAsync(
            UiText.Get("UpdatingCoreStartup"),
            () => _runtime.SetStartupAsync("core", CoreStartupCheckBox.IsChecked == true),
            SettingsStatusText);
    }

    private async void TrayStartupCheckBox_Click(object sender, RoutedEventArgs e)
    {
        if (_updatingUi)
        {
            return;
        }
        await ExecuteActionAsync(
            UiText.Get("UpdatingTrayStartup"),
            () => _runtime.SetStartupAsync("tray", TrayStartupCheckBox.IsChecked == true),
            SettingsStatusText);
    }

    private void SelectLogLevel(string value)
    {
        foreach (var item in LogLevelComboBox.Items.OfType<ComboBoxItem>())
        {
            if (string.Equals(item.Content?.ToString(), value, StringComparison.OrdinalIgnoreCase))
            {
                LogLevelComboBox.SelectedItem = item;
                return;
            }
        }
        LogLevelComboBox.SelectedIndex = 1;
    }

    private string SelectedLogLevel() =>
        (LogLevelComboBox.SelectedItem as ComboBoxItem)?.Content?.ToString() ?? "info";

    private void OpenLogsButton_Click(object sender, RoutedEventArgs e)
    {
        try
        {
            _runtime.OpenLogsDirectory();
        }
        catch (Exception ex)
        {
            MessageBox.Show(this, ex.Message, "ACTOVO Workbench", MessageBoxButton.OK, MessageBoxImage.Error);
        }
    }

    private void OpenConfigButton_Click(object sender, RoutedEventArgs e)
    {
        try
        {
            _runtime.OpenConfigDirectory();
        }
        catch (Exception ex)
        {
            MessageBox.Show(this, ex.Message, "ACTOVO Workbench", MessageBoxButton.OK, MessageBoxImage.Error);
        }
    }

    private void PasswordBox_PreviewKeyDown(object sender, System.Windows.Input.KeyEventArgs e)
    {
        if (sender is not PasswordBox passwordBox || (Keyboard.Modifiers & ModifierKeys.Control) == 0)
        {
            return;
        }

        if (!_passwordHistory.TryGetValue(passwordBox, out var history))
        {
            history = new Stack<string>();
            _passwordHistory[passwordBox] = history;
        }

        switch (e.Key)
        {
            case Key.A:
                passwordBox.SelectAll();
                e.Handled = true;
                break;
            case Key.C:
                if (!string.IsNullOrEmpty(passwordBox.Password))
                {
                    Clipboard.SetText(passwordBox.Password);
                }
                e.Handled = true;
                break;
            case Key.X:
                history.Push(passwordBox.Password);
                if (!string.IsNullOrEmpty(passwordBox.Password))
                {
                    Clipboard.SetText(passwordBox.Password);
                }
                passwordBox.Clear();
                e.Handled = true;
                break;
            case Key.V:
                history.Push(passwordBox.Password);
                if (Clipboard.ContainsText())
                {
                    passwordBox.Password = Clipboard.GetText();
                    passwordBox.SelectAll();
                }
                e.Handled = true;
                break;
            case Key.Z:
                if (history.Count > 0)
                {
                    passwordBox.Password = history.Pop();
                    passwordBox.SelectAll();
                }
                e.Handled = true;
                break;
        }
    }

    private void MainWindow_Closing(object? sender, CancelEventArgs e)
    {
        if (Application.Current is App app && !app.ExitRequested)
        {
            e.Cancel = true;
            Hide();
            FooterStatusText.Text = UiText.Get("MinimizedToTray");
        }
    }
}
