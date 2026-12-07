using System.Windows;
using System.Windows.Controls;
using Point = System.Windows.Point;

namespace Actovo.Workbench;

public partial class ExecutionWindow
{
    private const int PeerGraphColumns = 3;
    private const double PeerGraphNodeWidth = 166, PeerGraphNodeHeight = 48, PeerGraphSpacing = 24;
    private readonly Dictionary<string, System.Windows.Controls.Button> _peerGraphNodes = [];
    private readonly Dictionary<string, string> _peerGraphPlatforms = [];
    private Point _peerPanStart;
    private Vector _peerPanOffset;
    private System.Windows.Input.MouseButton _peerPanButton;

    private void BuildPeerGraph(IReadOnlyList<PeerDevice> devices)
    {
        _peerGraphNodes.Clear();
        _peerGraphPlatforms.Clear();
        PeerGraphCanvas.Children.Clear();

        var local = devices[1];
        var remotes = devices.Skip(2).ToArray();
        var columns = Math.Clamp(remotes.Length, 1, PeerGraphColumns);
        var rows = (remotes.Length + columns - 1) / columns;
        PeerGraphCanvas.Width = columns * (PeerGraphNodeWidth + PeerGraphSpacing) + PeerGraphSpacing;
        PeerGraphCanvas.Height = (rows + 1) * (PeerGraphNodeHeight + PeerGraphSpacing) + PeerGraphSpacing;
        var center = new Point(PeerGraphCanvas.Width / 2, PeerGraphSpacing + PeerGraphNodeHeight / 2);
        for (var index = 0; index < remotes.Length; index++)
        {
            var column = index % columns;
            var row = index / columns;
            var point = new Point(PeerGraphSpacing + PeerGraphNodeWidth / 2 + column * (PeerGraphNodeWidth + PeerGraphSpacing),
                center.Y + (row + 1) * (PeerGraphNodeHeight + PeerGraphSpacing));
            if (_peerNetworkEnabled)
            {
                var line = new System.Windows.Shapes.Line
                {
                    X1 = center.X, Y1 = center.Y, X2 = point.X, Y2 = point.Y, StrokeThickness = 1,
                    IsHitTestVisible = false,
                };
                line.SetResourceReference(System.Windows.Shapes.Shape.StrokeProperty, "SeparatorBrush");
                Canvas.SetZIndex(line, -1);
                PeerGraphCanvas.Children.Add(line);
            }
            AddPeerGraphNode(remotes[index], point);
        }
        AddPeerGraphNode(local, center);
        UpdatePeerGraphSelection();
    }

    private void AddPeerGraphNode(PeerDevice device, Point position)
    {
        var button = new System.Windows.Controls.Button
        {
            Width = PeerGraphNodeWidth, Height = PeerGraphNodeHeight, Margin = new Thickness(0),
            HorizontalContentAlignment = System.Windows.HorizontalAlignment.Left,
            Content = GraphNodeLabel(device, device.Platform, ""),
            Tag = device,
        };
        System.Windows.Automation.AutomationProperties.SetName(button, device.Name);
        button.Click += (_, _) => PeerDevicesList.SelectedItem = device;
        button.KeyDown += (_, e) =>
        {
            if (e.Key != System.Windows.Input.Key.Enter) return;
            PeerDevicesList.SelectedItem = device;
            e.Handled = true;
        };
        Canvas.SetLeft(button, position.X - PeerGraphNodeWidth / 2);
        Canvas.SetTop(button, position.Y - PeerGraphNodeHeight / 2);
        _peerGraphNodes.Add(device.Id, button);
        PeerGraphCanvas.Children.Add(button);
    }

    private static string GraphNodeLabel(PeerDevice device, string platform, string state)
    {
        var system = platform switch
        {
            "windows" => "Windows", "darwin" => "macOS", "linux" => "Linux", "android" => "Android",
            _ => "",
        };
        var status = state switch
        {
            "completed" or "partial" => "可访问",
            "cached" => "离线缓存",
            "denied" => "无访问权限",
            "unavailable" => "暂不可达",
            _ => device.Id == LocalPeer ? "本机" : "未获取",
        };
        var role = device.RecallHost ? "   Recall 主机" : "";
        return device.Name + role + "\n" + (system.Length > 0 ? system + "   " : "") + status;
    }

    private void UpdatePeerGraphSelection()
    {
        var selected = (PeerDevicesList.SelectedItem as PeerDevice)?.Id;
        foreach (var (id, node) in _peerGraphNodes)
            node.SetResourceReference(System.Windows.Controls.Control.BorderBrushProperty, id == selected ? "AccentBrush" : "ActionBorderBrush");
    }

    private void UpdatePeerGraphDevice(string id, string platform, string state)
    {
        if (!_peerGraphNodes.TryGetValue(id, out var node) || node.Tag is not PeerDevice device) return;
        if (platform.Length == 0 && _peerGraphPlatforms.TryGetValue(id, out var saved)) platform = saved;
        if (platform.Length == 0) platform = device.Platform;
        _peerGraphPlatforms[id] = platform;
        node.Content = GraphNodeLabel(device, platform, state);
    }

    private void FitPeerGraph_Click(object sender, RoutedEventArgs e)
    {
        var scale = Math.Min(PeerGraphViewport.ViewportWidth / PeerGraphCanvas.Width,
            PeerGraphViewport.ViewportHeight / PeerGraphCanvas.Height);
        if (!double.IsFinite(scale) || scale <= 0) return;
        PeerGraphZoom.Value = Math.Min(1, scale);
        PeerGraphViewport.ScrollToHorizontalOffset(0);
        PeerGraphViewport.ScrollToVerticalOffset(0);
    }

    private void PeerGraphZoom_Changed(object sender, RoutedPropertyChangedEventArgs<double> e)
    {
        if (PeerGraphScale is null) return;
        PeerGraphScale.ScaleX = PeerGraphScale.ScaleY = e.NewValue;
    }

    private void PeerGraphMouseDown(object sender, System.Windows.Input.MouseButtonEventArgs e)
    {
        if (e.ChangedButton != System.Windows.Input.MouseButton.Middle &&
            (e.ChangedButton != System.Windows.Input.MouseButton.Left || !ReferenceEquals(e.OriginalSource, PeerGraphCanvas)))
            return;
        _peerPanStart = e.GetPosition(PeerGraphViewport);
        _peerPanOffset = new Vector(PeerGraphViewport.HorizontalOffset, PeerGraphViewport.VerticalOffset);
        _peerPanButton = e.ChangedButton;
        PeerGraphViewport.CaptureMouse();
        e.Handled = true;
    }

    private void PeerGraphMouseMove(object sender, System.Windows.Input.MouseEventArgs e)
    {
        if (!PeerGraphViewport.IsMouseCaptured) return;
        var offset = _peerPanOffset + (_peerPanStart - e.GetPosition(PeerGraphViewport));
        PeerGraphViewport.ScrollToHorizontalOffset(offset.X);
        PeerGraphViewport.ScrollToVerticalOffset(offset.Y);
        e.Handled = true;
    }

    private void PeerGraphMouseUp(object sender, System.Windows.Input.MouseButtonEventArgs e)
    {
        if (!PeerGraphViewport.IsMouseCaptured || e.ChangedButton != _peerPanButton) return;
        PeerGraphViewport.ReleaseMouseCapture();
        e.Handled = true;
    }
}
