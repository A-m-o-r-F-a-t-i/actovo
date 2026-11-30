using System.Text.Json;
using System.Windows;
using System.Windows.Controls;
using FontFamily = System.Windows.Media.FontFamily;
using Button = System.Windows.Controls.Button;
using Orientation = System.Windows.Controls.Orientation;
using TextBox = System.Windows.Controls.TextBox;

namespace Actovo.Workbench;

public partial class ExecutionWindow
{
    private Window? _settingsEditor;

    private Task OpenCoreSettingsAsync()
    {
        if (_settingsEditor is not null)
        {
            _settingsEditor.Activate();
            return Task.CompletedTask;
        }

        var editor = new Window { Title = "Core 配置", Owner = this, Width = 860, Height = 650,
            MinWidth = 600, MinHeight = 440, WindowStartupLocation = WindowStartupLocation.CenterOwner };
        editor.SetResourceReference(BackgroundProperty, "PanelBackground");
        editor.SetResourceReference(ForegroundProperty, "PrimaryText");
        var path = new TextBlock { TextWrapping = TextWrapping.Wrap, Margin = new Thickness(0, 0, 0, 12) };
        var message = new TextBlock { TextWrapping = TextWrapping.Wrap, Margin = new Thickness(0, 6, 8, 0) };
        var body = new TextBox { AcceptsReturn = true, AcceptsTab = true, FontFamily = new FontFamily("Consolas"),
            VerticalScrollBarVisibility = ScrollBarVisibility.Auto, HorizontalScrollBarVisibility = ScrollBarVisibility.Auto };
        System.Windows.Automation.AutomationProperties.SetName(body, "TOML 配置");
        var save = new Button { Content = "保存", IsEnabled = false, MinWidth = 72 };
        var reload = new Button { Content = "重新读取", MinWidth = 84, Margin = new Thickness(0, 0, 8, 0) };
        var controls = new StackPanel { Orientation = Orientation.Horizontal, HorizontalAlignment = System.Windows.HorizontalAlignment.Right };
        controls.Children.Add(reload);
        controls.Children.Add(save);
        var footer = new DockPanel { Margin = new Thickness(0, 12, 0, 0) };
        DockPanel.SetDock(controls, Dock.Right);
        footer.Children.Add(controls);
        footer.Children.Add(message);
        var layout = new DockPanel { Margin = new Thickness(24) };
        DockPanel.SetDock(path, Dock.Top);
        DockPanel.SetDock(footer, Dock.Bottom);
        layout.Children.Add(path);
        layout.Children.Add(footer);
        layout.Children.Add(body);
        editor.Content = layout;
        _settingsEditor = editor;

        var revision = "";
        var closed = false;
        var changed = false;
        var running = false;
        var scope = CancellationTokenSource.CreateLinkedTokenSource(_lifetime.Token);
        var token = scope.Token;
        editor.Closed += (_, _) =>
        {
            closed = true;
            scope.Cancel();
            scope.Dispose();
            _settingsEditor = null;
        };
        body.TextChanged += (_, _) =>
        {
            if (running) return;
            changed = true;
            save.IsEnabled = revision.Length != 0;
        };

        async Task ReadOrSaveAsync(bool writing)
        {
            if (running || closed) return;
            running = true;
            save.IsEnabled = reload.IsEnabled = false;
            body.IsReadOnly = true;
            try
            {
                var response = writing
                    ? await _client.UpdateConfigAsync(revision, body.Text, token)
                    : await _client.DeviceRequestAsync("/v1/config", token);
                if (closed) return;
                revision = Field(response, "revision");
                path.Text = Field(response, "path");
                body.Text = Field(response, "toml");
                changed = false;
                message.Text = writing ? "已保存。设备互联及凭据设置立即生效。" : "";
            }
            catch (OperationCanceledException) when (closed) { }
            catch (Exception error) when (error is System.Net.Http.HttpRequestException or System.IO.IOException or JsonException or ArgumentException or InvalidOperationException or OperationCanceledException)
            {
                if (!closed) message.Text = error.Message;
            }
            finally
            {
                running = false;
                if (!closed)
                {
                    reload.IsEnabled = true;
                    save.IsEnabled = changed && revision.Length != 0;
                    body.IsReadOnly = false;
                }
            }
        }

        save.Click += async (_, _) => await ReadOrSaveAsync(true);
        reload.Click += async (_, _) => await ReadOrSaveAsync(false);
        editor.Loaded += async (_, _) => await ReadOrSaveAsync(false);
        editor.Show();
        return Task.CompletedTask;
    }
}
