using System.IO;
using System.Text.Json;
using System.Windows;
using System.Windows.Controls;
using System.Windows.Input;
using System.Windows.Media;
using Brushes = System.Windows.Media.Brushes;
using Button = System.Windows.Controls.Button;
using CheckBox = System.Windows.Controls.CheckBox;
using HorizontalAlignment = System.Windows.HorizontalAlignment;
using MessageBox = System.Windows.MessageBox;
using Orientation = System.Windows.Controls.Orientation;
using TextBox = System.Windows.Controls.TextBox;

namespace Actovo.Workbench;

public partial class MainWindow
{
    private List<AcpProfileSettings> _acpProfiles = [];
    private string _acpDefaultProfile = "";

    private void AcpOverviewToggle_Changed(object sender, RoutedEventArgs e)
    {
        if (_updatingUi || sender is not CheckBox toggle || toggle.Tag is not string key)
        {
            return;
        }

        if (key.StartsWith("builtin:", StringComparison.Ordinal))
        {
            var kind = key["builtin:".Length..];
            var index = _acpProfiles.FindIndex(profile => profile.Kind == kind);
            if (index >= 0)
            {
                UpdateAcpProfileEnabled(index, toggle.IsChecked == true);
            }
            else if (toggle.IsChecked == true)
            {
                var resolution = _runtime.ResolveAcpAdapter(kind);
                _acpProfiles.Add(new AcpProfileSettings
                {
                    Id = kind,
                    Kind = kind,
                    Command = resolution.Command,
                    Args = resolution.Arguments.ToList(),
                    Enabled = true
                });
                if (_acpDefaultProfile.Length == 0)
                {
                    _acpDefaultProfile = kind;
                }
            }
        }
        else if (key.StartsWith("profile:", StringComparison.Ordinal))
        {
            var profileId = key["profile:".Length..];
            var index = _acpProfiles.FindIndex(profile => profile.Id == profileId);
            if (index >= 0)
            {
                UpdateAcpProfileEnabled(index, toggle.IsChecked == true);
            }
        }
        RefreshAcpProfileOverview();
    }

    private void UpdateAcpProfileEnabled(int index, bool enabled)
    {
        var profileId = _acpProfiles[index].Id;
        _acpProfiles[index].Enabled = enabled;
        if (!enabled && _acpDefaultProfile == profileId)
        {
            var replacement = _acpProfiles.FirstOrDefault(profile => profile.Id != profileId && profile.Enabled);
            _acpDefaultProfile = replacement?.Id ?? "";
        }
        if (enabled && _acpDefaultProfile.Length == 0)
        {
            _acpDefaultProfile = profileId;
        }
    }

    private void AcpDefaultProfile_SelectionChanged(object sender, SelectionChangedEventArgs e)
    {
        if (!IsInitialized || _updatingUi || AcpDefaultProfileComboBox.SelectedItem is not ComboBoxItem item || item.Tag is not string profileId)
        {
            return;
        }
        if (_acpProfiles.Any(profile => profile.Id == profileId && profile.Enabled))
        {
            _acpDefaultProfile = profileId;
        }
    }

    private void AcpAddCustomProfile_Click(object sender, RoutedEventArgs e)
    {
        if (_updatingUi)
        {
            return;
        }
        var result = ShowCustomAcpProfileDialog(null);
        if (result is null)
        {
            return;
        }
        var id = UniqueCustomAcpProfileId(result.Name);
        _acpProfiles.Add(new AcpProfileSettings
        {
            Id = id,
            DisplayName = result.Name,
            Kind = "custom",
            Command = result.Command,
            Args = result.Arguments,
            Enabled = false
        });
        RefreshAcpProfileOverview();
    }

    private void AcpCustomProfileEdit_Click(object sender, MouseButtonEventArgs e)
    {
        if (_updatingUi || sender is not TextBlock label || label.Tag is not string profileId)
        {
            return;
        }
        var index = _acpProfiles.FindIndex(profile => profile.Id == profileId);
        if (index < 0 || _acpProfiles[index].Kind != "custom")
        {
            return;
        }
        var result = ShowCustomAcpProfileDialog(_acpProfiles[index]);
        if (result is null)
        {
            return;
        }
        if (result.DeleteRequested)
        {
            var removedId = _acpProfiles[index].Id;
            _acpProfiles.RemoveAt(index);
            if (_acpDefaultProfile == removedId)
            {
                _acpDefaultProfile = _acpProfiles.FirstOrDefault(profile => profile.Enabled)?.Id ?? "";
            }
        }
        else
        {
            // 自定义 Agent 的内部 ID 是已有 Session 身份的一部分；编辑只更新用户可见配置，绝不重生成 ID。
            var profile = _acpProfiles[index];
            profile.DisplayName = result.Name;
            profile.Command = result.Command;
            profile.Args = result.Arguments;
            _acpProfiles[index] = profile;
        }
        RefreshAcpProfileOverview();
    }

    private CustomAcpProfileDialogResult? ShowCustomAcpProfileDialog(AcpProfileSettings? existing)
    {
        var editing = existing is not null;
        var dialog = new Window
        {
            Title = UiText.Get(editing ? "EditCustomAcpTitle" : "AddCustomAcpTitle"),
            Owner = this,
            Width = 520,
            SizeToContent = SizeToContent.Height,
            WindowStartupLocation = WindowStartupLocation.CenterOwner,
            ResizeMode = ResizeMode.NoResize,
            ShowInTaskbar = false
        };
        var nameInput = new TextBox { Text = existing is null ? "" : AcpDisplayName(existing), Margin = new Thickness(0, 5, 0, 10) };
        var commandInput = new TextBox { Text = existing?.Command ?? "", Margin = new Thickness(0, 5, 0, 10) };
        var argsInput = new TextBox
        {
            Text = JsonSerializer.Serialize(existing?.Args ?? []),
            Margin = new Thickness(0, 5, 0, 14)
        };
        var save = new Button { Content = UiText.Get(editing ? "Save" : "Add"), IsDefault = true, MinWidth = 88, Height = 32, Margin = new Thickness(8, 0, 0, 0) };
        var cancel = new Button { Content = UiText.Get("Cancel"), IsCancel = true, MinWidth = 88, Height = 32, Margin = new Thickness(8, 0, 0, 0) };
        var delete = new Button { Content = UiText.Get("Delete"), MinWidth = 88, Height = 32 };
        var deleteRequested = false;
        save.Click += (_, _) =>
        {
            if (nameInput.Text.Trim().Length == 0)
            {
                nameInput.Focus();
                return;
            }
            if (!TryReadAcpArguments(argsInput.Text, out _))
            {
                MessageBox.Show(dialog, UiText.Get("ArgsJsonInvalid"), "ACTOVO Workbench", MessageBoxButton.OK, MessageBoxImage.Warning);
                argsInput.Focus();
                return;
            }
            dialog.DialogResult = true;
        };
        delete.Click += (_, _) =>
        {
            deleteRequested = true;
            dialog.DialogResult = true;
        };
        var buttons = new Grid { Margin = new Thickness(0, 4, 0, 0) };
        buttons.ColumnDefinitions.Add(new ColumnDefinition { Width = GridLength.Auto });
        buttons.ColumnDefinitions.Add(new ColumnDefinition { Width = new GridLength(1, GridUnitType.Star) });
        buttons.ColumnDefinitions.Add(new ColumnDefinition { Width = GridLength.Auto });
        var rightButtons = new StackPanel { Orientation = Orientation.Horizontal, HorizontalAlignment = HorizontalAlignment.Right };
        if (editing)
        {
            Grid.SetColumn(delete, 0);
            buttons.Children.Add(delete);
        }
        rightButtons.Children.Add(save);
        rightButtons.Children.Add(cancel);
        Grid.SetColumn(rightButtons, 2);
        buttons.Children.Add(rightButtons);
        var content = new StackPanel { Margin = new Thickness(18) };
        content.Children.Add(new TextBlock { Text = UiText.Get("Name"), FontWeight = FontWeights.SemiBold });
        content.Children.Add(nameInput);
        content.Children.Add(new TextBlock { Text = UiText.Get("Command"), FontWeight = FontWeights.SemiBold });
        content.Children.Add(commandInput);
        content.Children.Add(new TextBlock { Text = UiText.Get("ArgsJson"), FontWeight = FontWeights.SemiBold });
        content.Children.Add(argsInput);
        content.Children.Add(buttons);
        dialog.Content = content;
        dialog.Loaded += (_, _) => nameInput.Focus();
        if (dialog.ShowDialog() != true)
        {
            return null;
        }
        if (deleteRequested)
        {
            return new CustomAcpProfileDialogResult("", "", [], true);
        }
        _ = TryReadAcpArguments(argsInput.Text, out var arguments);
        return new CustomAcpProfileDialogResult(
            nameInput.Text.Trim(),
            commandInput.Text.Trim(),
            arguments,
            false);
    }

    private string UniqueCustomAcpProfileId(string name)
    {
        var chars = name.ToLowerInvariant().Select(character =>
            character is >= 'a' and <= 'z' or >= '0' and <= '9' ? character : '-').ToArray();
        var baseId = new string(chars);
        while (baseId.Contains("--", StringComparison.Ordinal))
        {
            baseId = baseId.Replace("--", "-", StringComparison.Ordinal);
        }
        baseId = baseId.Trim('-');
        if (baseId.Length == 0)
        {
            baseId = "custom";
        }
        if (baseId is "codex" or "claude" or "grok")
        {
            baseId += "-custom";
        }
        if (baseId.Length > 48)
        {
            baseId = baseId[..48].TrimEnd('-');
        }
        var existing = _acpProfiles.Select(profile => profile.Id).ToHashSet(StringComparer.Ordinal);
        if (!existing.Contains(baseId))
        {
            return baseId;
        }
        var suffix = 2;
        while (existing.Contains($"{baseId}-{suffix}"))
        {
            suffix++;
        }
        return $"{baseId}-{suffix}";
    }

    private static AcpProfileSettings CloneAcpProfile(AcpProfileSettings profile) => new()
    {
        Id = profile.Id,
        DisplayName = profile.DisplayName,
        Kind = profile.Kind,
        Command = profile.Command,
        Args = [.. profile.Args],
        EnvFromEnv = profile.EnvFromEnv is null ? null : new Dictionary<string, string>(profile.EnvFromEnv),
        Enabled = profile.Enabled
    };

    private void RefreshAcpProfileOverview()
    {
        var previous = _updatingUi;
        _updatingUi = true;
        try
        {
            AcpProfileListPanel.Children.Clear();
            foreach (var kind in new[] { "codex", "claude", "grok" })
            {
                var profile = _acpProfiles.FirstOrDefault(item => item.Kind == kind);
                AcpProfileListPanel.Children.Add(BuildAcpOverviewRow(kind, profile));
            }
            foreach (var profile in _acpProfiles.Where(profile => profile.Kind == "custom"))
            {
                AcpProfileListPanel.Children.Add(BuildAcpOverviewRow("custom", profile));
            }
            RefreshAcpDefaultProfileOptions();
        }
        finally
        {
            _updatingUi = previous;
        }
    }

    private void RefreshAcpDefaultProfileOptions()
    {
        var enabledProfiles = _acpProfiles.Where(profile => profile.Enabled).ToList();
        if (!enabledProfiles.Any(profile => profile.Id == _acpDefaultProfile))
        {
            _acpDefaultProfile = enabledProfiles.FirstOrDefault()?.Id ?? "";
        }

        AcpDefaultProfileComboBox.Items.Clear();
        foreach (var profile in enabledProfiles)
        {
            var item = new ComboBoxItem { Content = AcpDisplayName(profile), Tag = profile.Id };
            AcpDefaultProfileComboBox.Items.Add(item);
            if (profile.Id == _acpDefaultProfile)
            {
                AcpDefaultProfileComboBox.SelectedItem = item;
            }
        }
        AcpDefaultProfileComboBox.IsEnabled = !_settingsSaving && enabledProfiles.Count > 0;
    }

    private Border BuildAcpOverviewRow(string kind, AcpProfileSettings? profile)
    {
        var name = profile is not null ? AcpDisplayName(profile) : AgentDisplayName(kind);
        var nameView = new TextBlock
        {
            Text = name,
            FontWeight = FontWeights.Medium,
            VerticalAlignment = VerticalAlignment.Center
        };
        if (profile?.Kind == "custom")
        {
            nameView.Tag = profile.Id;
            nameView.Cursor = System.Windows.Input.Cursors.Hand;
            nameView.MouseLeftButtonUp += AcpCustomProfileEdit_Click;
        }
        var toggle = new CheckBox
        {
            IsChecked = profile?.Enabled == true,
            Tag = profile is null ? $"builtin:{kind}" : $"profile:{profile.Id}",
            VerticalAlignment = VerticalAlignment.Center
        };
        toggle.Checked += AcpOverviewToggle_Changed;
        toggle.Unchecked += AcpOverviewToggle_Changed;

        var row = new Grid();
        row.ColumnDefinitions.Add(new ColumnDefinition { Width = new GridLength(1, GridUnitType.Star) });
        row.ColumnDefinitions.Add(new ColumnDefinition { Width = GridLength.Auto });
        Grid.SetColumn(nameView, 0);
        Grid.SetColumn(toggle, 1);
        row.Children.Add(nameView);
        row.Children.Add(toggle);

        var container = new Border
        {
            Child = row,
            HorizontalAlignment = HorizontalAlignment.Stretch,
            BorderThickness = new Thickness(0, 0, 0, 1),
            Padding = new Thickness(8, 8, 8, 8)
        };
        container.SetResourceReference(Border.BorderBrushProperty, "SeparatorBrush");
        return container;
    }

    private static string AcpDisplayName(AcpProfileSettings profile)
    {
        if (profile.Kind != "custom")
        {
            return AgentDisplayName(profile.Kind);
        }
        var name = (profile.DisplayName ?? "").Trim();
        return name.Length == 0 ? profile.Id : name;
    }

    private static bool IsValidAcpProfileId(string value) =>
        value.Length is >= 1 and <= 64 && value.All(character =>
            character is >= 'a' and <= 'z'
            or >= 'A' and <= 'Z'
            or >= '0' and <= '9'
            or '.' or '_' or '-');

    private async void SaveAgents_Click(object sender, RoutedEventArgs e)
    {
        if (_settingsSaving || !_settingsLoaded) return;
        var settings = new ControlPanelSettings
        {
            AcpEnabled = AcpEnabledCheckBox.IsChecked == true,
            AcpProfiles = _acpProfiles.Select(CloneAcpProfile).ToList(),
            AcpDefaultProfile = _acpDefaultProfile,
        };
        var error = ValidateAgentProfiles(settings);
        if (error is not null)
        {
            AgentsStatusText.Text = error;
            return;
        }
        await ExecuteActionAsync(UiText.Get("SavingAndRestarting"),
            () => SaveSettingsSnapshotAsync(settings, () => _runtime.SaveAgentProfilesAsync(settings)),
            AgentsStatusText);
    }

    private string? ValidateAgentProfiles(ControlPanelSettings settings)
    {
        if (settings.AcpEnabled && !settings.AcpProfiles.Any(profile => profile.Enabled))
            return "Enable at least one Coding Agent profile.";
        foreach (var profile in settings.AcpProfiles)
        {
            if (!IsValidAcpProfileId(profile.Id)) return $"Invalid Coding Agent profile ID: {profile.Id}";
            if ((profile.Kind is "codex" or "claude" or "grok") && profile.Id != profile.Kind)
                return $"Built-in Coding Agent {profile.Kind} must use profile ID {profile.Kind}.";
            if (profile.Kind == "custom" && (profile.Id is "codex" or "claude" or "grok"))
                return $"Custom Coding Agent profile ID {profile.Id} is reserved.";
            if (!string.IsNullOrWhiteSpace(profile.Command) && !Path.IsPathFullyQualified(profile.Command))
                return $"Coding Agent profile {profile.Id} command must be an absolute path.";
            if (!settings.AcpEnabled || !profile.Enabled) continue;
            var resolution = _runtime.ResolveAcpAdapter(profile.Kind, profile.Command, profile.Args);
            if (!resolution.Available) return resolution.Message;
            profile.Command = resolution.Command;
            profile.Args = resolution.Arguments.ToList();
        }
        return settings.AcpEnabled && !settings.AcpProfiles.Any(profile => profile.Id == settings.AcpDefaultProfile && profile.Enabled)
            ? "The default Coding Agent profile must reference an enabled profile." : null;
    }

    private static string AgentDisplayName(string agent) => agent switch
    {
        "codex" => "Codex",
        "claude" => "Claude",
        "grok" => "Grok Build",
        "custom" => UiText.Get("Custom"),
        _ => throw new ArgumentOutOfRangeException(nameof(agent), agent, UiText.Get("UnsupportedCodingAgent"))
    };

    private static bool TryReadAcpArguments(string raw, out List<string> arguments)
    {
        arguments = [];
        var value = raw.Trim();
        if (value.Length == 0)
        {
            return true;
        }
        try
        {
            var decoded = JsonSerializer.Deserialize<List<string>>(value);
            if (decoded is null)
            {
                return false;
            }
            arguments = decoded;
            return true;
        }
        catch (JsonException)
        {
            return false;
        }
    }

    private sealed record CustomAcpProfileDialogResult(
        string Name,
        string Command,
        List<string> Arguments,
        bool DeleteRequested);
}
