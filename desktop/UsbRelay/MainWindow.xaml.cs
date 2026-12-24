using System;
using System.Collections.Generic;
using System.Globalization;
using System.IO;
using System.Linq;
using System.Runtime.InteropServices;
using System.Threading.Tasks;
using System.Windows;
using System.Windows.Automation;
using System.Windows.Automation.Peers;
using System.Windows.Controls;
using System.Windows.Interop;
using System.Windows.Media;
using System.Windows.Media.Imaging;
namespace UsbRelayDesktop;

public partial class MainWindow : Window
{
    private readonly Backend? backend; private Snapshot current = new(); private bool editing, applying, restoringSelection; private string lastActiveSerial = ""; private string? manualSerial; private readonly Queue<(double down, double up)> history = new(); public event Action<Snapshot>? SnapshotApplied;
    [DllImport("dwmapi.dll")] private static extern int DwmSetWindowAttribute(IntPtr handle, int attribute, ref int value, int size);
    public MainWindow(Backend? backend)
    {
        InitializeComponent();
        Height = Math.Max(MinHeight, Math.Min(Height, SystemParameters.WorkArea.Height - 40));
        this.backend = backend;
        SourceInitialized += (s, e) => { if (!SystemParameters.HighContrast) { int dark = 1; DwmSetWindowAttribute(new WindowInteropHelper(this).Handle, 20, ref dark, 4); } };
        if (backend != null)
        {
            backend.Changed += snapshot => Dispatcher.InvokeAsync(() => Apply(snapshot));
            backend.Failed += message => Dispatcher.InvokeAsync(() => { HeroMessage.Text = message; HeroTitle.Text = UiText.Get("HeroAttention"); StatusText.Text = UiText.Get("StatusUnavailable"); StatusBadge.Background = (Brush)FindResource("StatusSurface"); StatusText.Foreground = (Brush)FindResource("StatusText"); ShowGuidance(UiText.Get("AttentionGuidance")); ShowWindow(); });
        }
    }
    public Settings CurrentSettings => current.Settings;
    public void ShowWindow()
    {
        if (!IsVisible)
            Show();
        WindowState = WindowState.Normal;
        Activate();
    }
    public void Apply(Snapshot snapshot)
    {
        foreach (var device in snapshot.Devices)
            device.Model = UiText.DisplayModel(device.Model);
        foreach (var phone in snapshot.Trusted)
            phone.Model = UiText.DisplayModel(phone.Model);
        current = snapshot;
        bool connected = snapshot.State == "connected";
        string? selected = (DeviceSelector.SelectedItem as Device)?.Serial;
        // Replacing the list clears the selection for a moment; update the buttons once, after it is restored.
        // An unchanged list keeps its items source so the focused control is not rebuilt every second.
        restoringSelection = true;
        if (DevicesChanged(snapshot.Devices))
            DeviceSelector.ItemsSource = snapshot.Devices;
        DeviceSelector.SelectedItem = PreferredDevice(snapshot.Serial, selected);
        restoringSelection = false;
        DeviceSelector.IsEnabled = snapshot.Devices.Count > 0;
        UpdateButtons();
        DownloadText.Text = snapshot.DownloadMbps.ToString("F1", CultureInfo.CurrentCulture);
        UploadText.Text = snapshot.UploadMbps.ToString("F1", CultureInfo.CurrentCulture);
        DownloadTotal.Text = string.Format(CultureInfo.CurrentCulture, UiText.Get("DownloadTotalFormat"), Size(snapshot.DownloadBytes));
        UploadTotal.Text = string.Format(CultureInfo.CurrentCulture, UiText.Get("UploadTotalFormat"), Size(snapshot.UploadBytes));
        UptimeText.Text = connected ? TimeSpan.FromSeconds(snapshot.UptimeSeconds).ToString(@"hh\:mm\:ss") : UiText.Get("UptimePlaceholder");
        PressureText.Text = string.Format(CultureInfo.CurrentCulture, UiText.Get("QueueRejectionsFormat"), snapshot.QueueRejections.ToString("N0", CultureInfo.CurrentCulture));
        HostPinText.Text = snapshot.HostPin;
        if (TrustedChanged(snapshot.Trusted))
            TrustedList.ItemsSource = snapshot.Trusted;
        NoTrustedText.Visibility = snapshot.Trusted.Count == 0 ? Visibility.Visible : Visibility.Collapsed;
        history.Enqueue((snapshot.DownloadMbps, snapshot.UploadMbps));
        while (history.Count > 30)
            history.Dequeue();
        DrawChart();
        if (!editing)
        {
            applying = true;
            StartupCheck.IsChecked = snapshot.Settings.StartWithWindows;
            StartMinimizedCheck.IsChecked = snapshot.Settings.StartMinimized;
            AutoConnectCheck.IsChecked = snapshot.Settings.AutoConnect;
            MinimizeCheck.IsChecked = snapshot.Settings.MinimizeToTray;
            CloseTrayCheck.IsChecked = snapshot.Settings.CloseToTray;
            LANCheck.IsChecked = snapshot.Settings.AllowLAN;
            IPv6Check.IsChecked = snapshot.Settings.AllowIPv6;
            DnsText.Text = snapshot.Settings.DNS;
            AdbPathText.Text = snapshot.Settings.ADBPath;
            applying = false;
        }
        SnapshotApplied?.Invoke(snapshot);
    }
    // Follow the active phone until the user picks another one. That choice lasts while its phone
    // stays attached and no different phone becomes active, so retries do not undo it.
    private Device? PreferredDevice(string activeSerial, string? selected)
    {
        var devices = (IReadOnlyList<Device>)DeviceSelector.ItemsSource;
        if (activeSerial != "" && activeSerial != lastActiveSerial)
        {
            lastActiveSerial = activeSerial;
            manualSerial = null;
        }
        var manual = devices.FirstOrDefault(d => d.Serial == manualSerial);
        if (manual == null)
            manualSerial = null;
        return manual ?? devices.FirstOrDefault(d => d.Serial == activeSerial) ?? devices.FirstOrDefault(d => d.Serial == selected) ?? devices.FirstOrDefault();
    }
    private bool DevicesChanged(List<Device> next)
    {
        if (DeviceSelector.ItemsSource is not IReadOnlyList<Device> currentList || currentList.Count != next.Count)
            return true;
        for (int i = 0; i < next.Count; i++)
        {
            Device before = currentList[i], after = next[i];
            if (before.Serial != after.Serial || before.Model != after.Model || before.State != after.State || before.Trusted != after.Trusted || before.PhoneSharingMessage != after.PhoneSharingMessage || before.Pin != after.Pin)
                return true;
        }
        return false;
    }
    private bool TrustedChanged(List<Trusted> next)
    {
        if (TrustedList.ItemsSource is not IReadOnlyList<Trusted> currentList || currentList.Count != next.Count)
            return true;
        for (int i = 0; i < next.Count; i++)
        {
            Trusted before = currentList[i], after = next[i];
            if (before.Serial != after.Serial || before.Model != after.Model || before.Pin != after.Pin || before.PairedAt != after.PairedAt)
                return true;
        }
        return false;
    }
    private static string Size(ulong value)
    {
        if (value >= 1073741824)
            return string.Format(CultureInfo.CurrentCulture, UiText.Get("SizeGiB"), value / 1073741824.0);
        if (value >= 1048576)
            return string.Format(CultureInfo.CurrentCulture, UiText.Get("SizeMiB"), value / 1048576.0);
        if (value >= 1024)
            return string.Format(CultureInfo.CurrentCulture, UiText.Get("SizeKiB"), value / 1024.0);
        return string.Format(CultureInfo.CurrentCulture, UiText.Get("SizeBytes"), value);
    }
    private void ShowGuidance(string message)
    {
        if (HeroGuidance.Text == message)
            return;
        HeroGuidance.Text = message;
        HeroGuidance.Visibility = message.Length == 0 ? Visibility.Collapsed : Visibility.Visible;
        // WPF does not announce a live region on its own when the text changes. Wait until layout
        // applied the change so screen readers see the new text, not the previous one.
        if (message.Length > 0)
            Dispatcher.InvokeAsync(() =>
            {
                if (HeroGuidance.Text == message && HeroGuidance.Visibility == Visibility.Visible)
                    UIElementAutomationPeer.CreatePeerForElement(HeroGuidance)?.RaiseAutomationEvent(AutomationEvents.LiveRegionChanged);
            }, System.Windows.Threading.DispatcherPriority.Loaded);
    }
    private void UpdateButtons()
    {
        var device = DeviceSelector.SelectedItem as Device;
        bool sharing = !string.IsNullOrEmpty(device?.PhoneSharingMessage);
        string state = sharing && !current.PhoneSwitching ? "phone_sharing" : current.State;
        bool connected = state == "connected";

        HeroMessage.Text = UiText.ManagerMessage(state == "phone_sharing" ? device!.PhoneSharingMessage : current.Message);
        StatusText.Text = UiText.GetStateBadge(state);
        StatusBadge.Background = (Brush)FindResource(connected ? "StatusConnectedSurface" : "StatusSurface");
        StatusText.Foreground = (Brush)FindResource(connected ? "StatusConnectedText" : "StatusText");
        HeroTitle.Text = state switch
        {
            "connected" => UiText.Get("HeroConnected"),
            "switching" => UiText.Get("HeroSwitching"),
            "phone_sharing" => UiText.Get("HeroPhoneSharing"),
            "reconnecting" => UiText.Get("HeroReconnecting"),
            "waiting_for_phone" => UiText.Get("HeroWaitingForPhone"),
            "adb_unavailable" => UiText.Get("HeroAdbUnavailable"),
            "security_error" => UiText.Get("HeroSecurityError"),
            "approval_required" => UiText.Get("HeroApprovalRequired"),
            "error" => UiText.Get("HeroError"),
            "connecting" => UiText.Get("HeroConnecting"),
            _ => UiText.Get("HeroReady")
        };
        EncryptionText.Text = sharing ? UiText.Get("EncryptionPhoneSharing") : connected ? UiText.Get("EncryptionConnected") : UiText.Get("EncryptionIdle");
        string guidance = state switch
        {
            "connected" => "",
            "switching" => UiText.Get("SwitchingGuidance"),
            "phone_sharing" => string.Format(CultureInfo.CurrentCulture, UiText.Get("PhoneSharingGuidance"), UiText.Get("UsePcInternet")),
            "reconnecting" => UiText.Get("ReconnectingGuidance"),
            "waiting_for_phone" => UiText.Get("WaitingGuidance"),
            "adb_unavailable" => UiText.Get("AdbUnavailableGuidance"),
            "security_error" => UiText.Get("SecurityErrorGuidance"),
            "approval_required" => UiText.Get("ApprovalRequiredGuidance"),
            "error" => UiText.Get("ErrorGuidance"),
            "connecting" => UiText.Get("ConnectingGuidance"),
            _ => current.Devices.Count == 0
                ? string.Format(CultureInfo.CurrentCulture, UiText.Get("FirstRunGuidance"), UiText.Get("TrustAndConnect"))
                : device != null && device.State != "device"
                    ? UiText.Get("DeviceNotReadyGuidance")
                    : ""
        };
        ShowGuidance(guidance);

        ConnectButton.IsEnabled = !current.PhoneSwitching && !sharing &&
            device?.State == "device" && string.IsNullOrEmpty(current.Serial);
        ConnectButton.Content = device?.Trusted == true ? UiText.Get("ConnectSecurely") : UiText.Get("TrustAndConnect");
        DisconnectButton.IsEnabled = !current.PhoneSwitching && current.Serial != "";
        SharingButton.Content = sharing ? UiText.Get("UsePcInternet") : UiText.Get("UsePhoneInternet");
        SharingButton.IsEnabled = !current.PhoneSwitching && device?.State == "device" &&
            (sharing || (device.Trusted && (current.Serial == "" || device.Serial == current.Serial)));
    }
    private void DeviceChanged(object sender, SelectionChangedEventArgs e)
    {
        if (restoringSelection)
            return;
        manualSerial = (DeviceSelector.SelectedItem as Device)?.Serial;
        UpdateButtons();
    }
    private void Navigate(object sender, RoutedEventArgs e)
    {
        if (sender is Button b)
            Page(b.Tag?.ToString() ?? "Connection");
    }
    public void Page(string page)
    {
        ConnectionPage.Visibility = page == "Connection" ? Visibility.Visible : Visibility.Collapsed;
        DevicesPage.Visibility = page == "Devices" ? Visibility.Visible : Visibility.Collapsed;
        SettingsPage.Visibility = page == "Settings" ? Visibility.Visible : Visibility.Collapsed;
        SecurityPage.Visibility = page == "Security" ? Visibility.Visible : Visibility.Collapsed;
    }
    private async Task Invoke(string method, string? serial = null, bool remember = false, Settings? settings = null)
    {
        if (backend == null)
            return;
        try
        {
            await backend.Send(method, serial, remember, settings);
        }
        catch (Exception error) { MessageBox.Show(this, error.Message, UiText.Get("AppTitle"), MessageBoxButton.OK, MessageBoxImage.Information); }
    }
    private async void Connect(object sender, RoutedEventArgs e)
    {
        if (DeviceSelector.SelectedItem is not Device d)
            return;
        if (!d.Trusted && MessageBox.Show(this, string.Format(CultureInfo.CurrentCulture, UiText.Get("PairPrompt"), d.Model), UiText.Get("PairTitle"), MessageBoxButton.YesNo, MessageBoxImage.Question) != MessageBoxResult.Yes)
            return;
        await Invoke("connect", d.Serial, true);
    }
    private async void SwitchSharing(object sender, RoutedEventArgs e)
    {
        if (DeviceSelector.SelectedItem is not Device device)
            return;
        SharingButton.IsEnabled = false;
        string method = device.PhoneSharingMessage == "" ? "usePhoneInternet" : "usePCInternet";
        await Invoke(method, device.Serial);
    }

    public async Task DisconnectAsync() => await Invoke("disconnect"); private async void Disconnect(object sender, RoutedEventArgs e) => await DisconnectAsync();
    private void ForgetLoaded(object sender, RoutedEventArgs e)
    {
        var button = (Button)sender;
        if (button.DataContext is Trusted phone)
            AutomationProperties.SetName(button, string.Format(CultureInfo.CurrentCulture, UiText.Get("ForgetFormat"), phone.Model));
    }
    private async void Forget(object sender, RoutedEventArgs e)
    {
        if (sender is Button b && b.Tag is string serial && MessageBox.Show(this, UiText.Get("ForgetPrompt"), UiText.Get("ForgetTitle"), MessageBoxButton.YesNo, MessageBoxImage.Question) == MessageBoxResult.Yes)
            await Invoke("forget", serial);
    }
    private void EditSettings(object sender, RoutedEventArgs e)
    {
        if (!applying)
        {
            editing = true;
            SavedText.Text = UiText.Get("UnsavedChanges");
        }
    }
    private void DnsEdited(object sender, TextChangedEventArgs e)
    {
        if (IsLoaded && !applying)
        {
            editing = true;
            SavedText.Text = UiText.Get("UnsavedChanges");
        }
    }
    private async void SaveSettings(object sender, RoutedEventArgs e)
    {
        if (backend == null)
            return;
        var next = new Settings { StartWithWindows = StartupCheck.IsChecked == true, StartMinimized = StartMinimizedCheck.IsChecked == true, AutoConnect = AutoConnectCheck.IsChecked == true, MinimizeToTray = MinimizeCheck.IsChecked == true, CloseToTray = CloseTrayCheck.IsChecked == true, AllowLAN = LANCheck.IsChecked == true, AllowIPv6 = IPv6Check.IsChecked == true, DNS = DnsText.Text.Trim(), ADBPath = AdbPathText.Text.Trim() };
        string? previous = StartupRegistration.Capture();
        try
        {
            StartupRegistration.Set(next.StartWithWindows, Environment.ProcessPath!);
            await backend.Send("settings", settings: next);
            editing = false;
            SavedText.Text = UiText.Get("PreferencesSaved");
        }
        catch (Exception error) { try { StartupRegistration.Restore(previous); } catch (Exception) { } MessageBox.Show(this, error.Message, UiText.Get("PreferencesErrorTitle"), MessageBoxButton.OK, MessageBoxImage.Information); }
    }
    private void BrowseAdb(object sender, RoutedEventArgs e)
    {
        var dialog = new Microsoft.Win32.OpenFileDialog { Filter = UiText.Get("AdbFilter"), Title = UiText.Get("AdbDialogTitle") };
        if (dialog.ShowDialog(this) == true)
            AdbPathText.Text = dialog.FileName;
    }
    private void CopyPin(object sender, RoutedEventArgs e)
    {
        if (current.HostPin != "")
            Clipboard.SetText(current.HostPin);
    }
    private void CopyDiagnostics(object sender, RoutedEventArgs e) => Clipboard.SetText(string.Format(CultureInfo.CurrentCulture, UiText.Get("DiagnosticsFormat"), UiText.Get("VersionLabel"), current.State, current.ActiveFlows, current.QueueRejections, current.Devices.Count));
    private void Help(object sender, RoutedEventArgs e) => new SetupWindow { Owner = this }.ShowDialog();
    private void OpenLicense(object sender, RoutedEventArgs e) => SetupWindow.Open(Path.Combine(AppContext.BaseDirectory, "LICENSE.txt"));
    private void OpenSource(object sender, RoutedEventArgs e) => SetupWindow.Open("https://github.com/enesoglu/android-usb-reverse-tethering");
    private void ChartSizeChanged(object sender, SizeChangedEventArgs e) => DrawChart();
    private void DrawChart()
    {
        if (TrafficCanvas == null || history.Count == 0)
            return;
        double width = Math.Max(1, TrafficCanvas.ActualWidth), height = TrafficCanvas.Height - 8, max = Math.Max(1, history.Max(p => Math.Max(p.down, p.up)));
        var down = new PointCollection();
        var up = new PointCollection();
        int index = 30 - history.Count;
        foreach (var value in history)
        {
            double x = index++ * width / 29;
            down.Add(new Point(x, height - value.down / max * (height - 5)));
            up.Add(new Point(x, height - value.up / max * (height - 5)));
        }
        DownloadLine.Points = down;
        UploadLine.Points = up;
    }
    public void RenderPreview(string path)
    {
        UpdateLayout();
        var visual = (FrameworkElement)Content;
        var bitmap = new RenderTargetBitmap((int)visual.ActualWidth, (int)visual.ActualHeight, 96, 96, PixelFormats.Pbgra32);
        bitmap.Render(visual);
        var encoder = new PngBitmapEncoder();
        encoder.Frames.Add(BitmapFrame.Create(bitmap));
        Directory.CreateDirectory(Path.GetDirectoryName(Path.GetFullPath(path))!);
        using var output = File.Create(path);
        encoder.Save(output);
    }
}
