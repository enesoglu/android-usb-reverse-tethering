using System;
using System.Collections;
using System.Collections.Generic;
using System.IO;
using System.Globalization;
using System.Linq;
using System.Security.Principal;
using System.Text.Json;
using System.Text.RegularExpressions;
using System.Threading;
using System.Threading.Tasks;
using System.Windows;
using System.Windows.Markup;
using System.Windows.Media;
using Forms = System.Windows.Forms;
using Drawing = System.Drawing;
namespace UsbRelayDesktop;

public partial class App : System.Windows.Application
{
    private Mutex? mutex; private EventWaitHandle? show, disconnectEvent, exitEvent; private RegisteredWaitHandle? registration, disconnectRegistration, exitRegistration; private Forms.NotifyIcon? tray;
    private Drawing.Icon? trayImage; private Backend? backend; private MainWindow? window; private bool exiting, trayTip;
    protected override async void OnStartup(StartupEventArgs e)
    {
        ApplyHighContrastPalette();
        base.OnStartup(e);
        if (e.Args.Contains("--self-test"))
        {
            await SelfTest(e.Args);
            return;
        }
        string scope = "Local\\UsbReverseTether." + WindowsIdentity.GetCurrent().User!.Value;
        mutex = new Mutex(false, scope);
        bool owns;
        try
        {
            owns = mutex.WaitOne(0);
        }
        catch (AbandonedMutexException) { owns = true; }
        if (!owns)
        {
            string action = e.Args.Contains("--disconnect") ? ".Disconnect" : e.Args.Contains("--exit") ? ".Exit" : ".Show";
            bool waitForExit = action == ".Exit" && e.Args.Contains("--wait");
            int exitCode = 0;
            try
            {
                // Keep an early exit signal alive until the primary registers its handler.
                using var wake = action == ".Exit"
                    ? new EventWaitHandle(false, EventResetMode.AutoReset, scope + action)
                    : EventWaitHandle.OpenExisting(scope + action);
                wake.Set();
                if (waitForExit)
                {
                    try
                    {
                        if (mutex.WaitOne(TimeSpan.FromSeconds(20)))
                            mutex.ReleaseMutex();
                        else
                            exitCode = 1;
                    }
                    catch (AbandonedMutexException) { mutex.ReleaseMutex(); }
                }
            }
            catch (Exception) { if (waitForExit) exitCode = 1; }
            Shutdown(exitCode);
            return;
        }
        if (e.Args.Contains("--disconnect") || e.Args.Contains("--exit"))
        {
            mutex.ReleaseMutex();
            Shutdown();
            return;
        }
        show = new EventWaitHandle(false, EventResetMode.AutoReset, scope + ".Show");
        registration = ThreadPool.RegisterWaitForSingleObject(show, (s, t) => Dispatcher.InvokeAsync(() => window?.ShowWindow()), null, Timeout.Infinite, false);
        disconnectEvent = new EventWaitHandle(false, EventResetMode.AutoReset, scope + ".Disconnect");
        exitEvent = new EventWaitHandle(false, EventResetMode.AutoReset, scope + ".Exit");
        disconnectRegistration = ThreadPool.RegisterWaitForSingleObject(disconnectEvent, (s, t) => Dispatcher.InvokeAsync(async () => { if (window != null) await window.DisconnectAsync(); }), null, Timeout.Infinite, false);
        exitRegistration = ThreadPool.RegisterWaitForSingleObject(exitEvent, (s, t) => Dispatcher.InvokeAsync(async () => await ExitAsync()), null, Timeout.Infinite, false);
        backend = new Backend();
        window = new MainWindow(backend);
        MainWindow = window;
        ConfigureTrayAndWindow();
        var initialSnapshot = new TaskCompletionSource<Snapshot>(TaskCreationOptions.RunContinuationsAsynchronously);
        void OnInitialSnapshot(Snapshot snapshot) => initialSnapshot.TrySetResult(snapshot);
        backend.Changed += OnInitialSnapshot;
        try
        {
            backend.Start();
            var snapshot = await initialSnapshot.Task.WaitAsync(TimeSpan.FromSeconds(12));
            PresentStartup(snapshot.Settings, e.Args.Contains("--background"));
            if (window.IsVisible && !PlatformTools.SetupCompleted)
                new SetupWindow { Owner = window }.ShowDialog();
        }
        catch (Exception error) { window.ShowWindow(); MessageBox.Show(window, error.Message, UiText.Get("StartErrorTitle"), MessageBoxButton.OK, MessageBoxImage.Error); }
        finally { backend.Changed -= OnInitialSnapshot; }
    }
    private void PresentStartup(Settings settings, bool background)
    {
        if (!background && !settings.StartMinimized)
            window?.ShowWindow();
    }
    private void ApplyHighContrastPalette()
    {
        if (!SystemParameters.HighContrast)
            return;
        Brush surface = SystemColors.WindowBrush;
        Brush text = SystemColors.WindowTextBrush;
        Brush highlight = SystemColors.HighlightBrush;
        Resources["Accent"] = highlight;
        Resources["AccentForeground"] = SystemColors.HighlightTextBrush;
        Resources["GuidanceText"] = text;
        Resources["Muted"] = text;
        Resources["Text"] = text;
        Resources["Surface"] = surface;
        Resources["Sidebar"] = surface;
        Resources["SidebarBorder"] = text;
        Resources["ButtonSurface"] = surface;
        Resources["Outline"] = text;
        Resources["FieldSurface"] = surface;
        Resources["Highlight"] = highlight;
        Resources["HighlightText"] = SystemColors.HighlightTextBrush;
        Resources["PopupSurface"] = surface;
        Resources["CardSurface"] = surface;
        Resources["CardBorder"] = text;
        Resources["LocalBadge"] = surface;
        Resources["LocalBadgeText"] = text;
        Resources["StatusSurface"] = surface;
        Resources["StatusText"] = text;
        Resources["StatusConnectedSurface"] = surface;
        Resources["StatusConnectedText"] = text;
        Resources["PhoneSurface"] = surface;
        Resources["PhoneText"] = text;
        Resources["UploadStroke"] = text;
        Resources["UploadStrokeDashArray"] = new DoubleCollection { 4, 3 };
        Resources["Focus"] = text;
    }
    private void ConfigureTrayAndWindow()
    {
        var view = window ?? throw new InvalidOperationException("Window is not initialized");
        using (var iconData = GetResourceStream(new Uri("pack://application:,,,/Assets/usb-relay.ico")).Stream)
        using (var source = new Drawing.Icon(iconData))
        {
            trayImage = (Drawing.Icon)source.Clone();
        }
        tray = new Forms.NotifyIcon { Text = UiText.Get("TrayTitle"), Icon = trayImage, Visible = true };
        var menu = new Forms.ContextMenuStrip();
        menu.Items.Add(UiText.Get("TrayOpen"), null, (s, a) => view.ShowWindow());
        menu.Items.Add(UiText.Get("NavPreferences"), null, (s, a) => { view.ShowWindow(); view.Page("Settings"); });
        var disconnectItem = menu.Items.Add(UiText.Get("Disconnect"), null, async (s, a) => await view.DisconnectAsync());
        disconnectItem.Enabled = false;
        menu.Items.Add(new Forms.ToolStripSeparator());
        menu.Items.Add(UiText.Get("TrayExit"), null, async (s, a) => await ExitAsync());
        tray.ContextMenuStrip = menu;
        tray.DoubleClick += (s, a) => view.ShowWindow();
        view.Closing += (s, a) => { if (!exiting && view.CurrentSettings.CloseToTray) { a.Cancel = true; HideToTray(); } else if (!exiting) { a.Cancel = true; _ = ExitAsync(); } };
        view.StateChanged += (s, a) => { if (view.WindowState == WindowState.Minimized && view.CurrentSettings.MinimizeToTray) HideToTray(); };
        view.SnapshotApplied += snapshot =>
        {
            disconnectItem.Enabled = !snapshot.PhoneSwitching && snapshot.Serial != "";
            if (tray != null)
            {
                string label = string.Format(CultureInfo.CurrentCulture, UiText.Get("TrayStateFormat"), UiText.GetTrayState(snapshot.State));
                tray.Text = label[..Math.Min(63, label.Length)];
            }
        };
    }
    private void HideToTray()
    {
        window?.Hide();
        if (!trayTip && tray != null)
        {
            trayTip = true;
            tray.ShowBalloonTip(2500, UiText.Get("TrayBalloonTitle"), UiText.Get("TrayBalloonBody"), Forms.ToolTipIcon.Info);
        }
    }
    private async Task ExitAsync()
    {
        if (exiting)
            return;
        exiting = true;
        if (tray != null)
        {
            tray.Visible = false;
            tray.Dispose();
            trayImage?.Dispose();
            trayImage = null;
            tray = null;
        }
        if (backend != null)
            await backend.DisposeAsync();
        registration?.Unregister(null);
        disconnectRegistration?.Unregister(null);
        exitRegistration?.Unregister(null);
        show?.Dispose();
        disconnectEvent?.Dispose();
        exitEvent?.Dispose();
        // The waiting helper acquires the mutex when this UI thread exits.
        window?.Close();
        Shutdown();
    }
    private static bool TamperedAssetsAreRejected()
    {
        string folder = Path.Combine(Path.GetTempPath(), "UsbRelayAssetTest-" + Guid.NewGuid().ToString("N"));
        Directory.CreateDirectory(folder);
        try
        {
            foreach (string name in new[] { "usb-relayd.exe", "usb-transfer-lab.apk" })
                File.Copy(Path.Combine(AppContext.BaseDirectory, name), Path.Combine(folder, name));
            using (var file = new FileStream(Path.Combine(folder, "usb-relayd.exe"), FileMode.Open, FileAccess.ReadWrite))
            {
                int first = file.ReadByte();
                file.Position = 0;
                file.WriteByte((byte)(first ^ 1));
            }
            try
            {
                Backend.VerifyAssets(folder);
                return false;
            }
            catch (IOException) { return true; }
        }
        finally
        {
            File.Delete(Path.Combine(folder, "usb-relayd.exe"));
            File.Delete(Path.Combine(folder, "usb-transfer-lab.apk"));
            Directory.Delete(folder);
        }
    }
    private static System.Windows.Controls.TextBlock? FindTextBlock(DependencyObject parent)
    {
        for (int i = 0; i < VisualTreeHelper.GetChildrenCount(parent); i++)
        {
            DependencyObject child = VisualTreeHelper.GetChild(parent, i);
            if (child is System.Windows.Controls.TextBlock text)
                return text;
            var nested = FindTextBlock(child);
            if (nested != null)
                return nested;
        }
        return null;
    }
    private async Task SelfTest(string[] args)
    {
        string output = args.SkipWhile(v => v != "--output").Skip(1).FirstOrDefault() ?? Path.Combine(Path.GetTempPath(), "usb-relay-preview.png");
        var result = new System.Collections.Generic.Dictionary<string, bool>();
        try
        {
            string? officialArchive = args.SkipWhile(v => v != "--platform-tools-archive").Skip(1).FirstOrDefault();
            foreach (var check in PlatformTools.SelfTest(officialArchive))
                result[check.Key] = check.Value;
            result["startup_registry_roundtrip"] = StartupRegistration.SelfTest();
            Backend.VerifyAssets(AppContext.BaseDirectory);
            result["asset_hashes_verified"] = true;
            result["tampered_assets_rejected"] = TamperedAssetsAreRejected();
            result["turkish_resources_complete"] = UiText.TurkishResourcesComplete();
            result["unsupported_language_uses_english"] = UiText.UnsupportedLanguageUsesEnglish();
            result["manager_message_lookup"] =
                UiText.ManagerMessage("Your phone is using this computer's Internet") == UiText.Get("ManagerPhoneUsingPcInternet")
                && UiText.ManagerMessage("Synthetic unknown manager text") == "Synthetic unknown manager text";
            var view = new MainWindow(null);
            window = view;
            MainWindow = view;
            trayTip = true;
            ConfigureTrayAndWindow();
            view.Title = UiText.Get("PreviewTitle");
            PresentStartup(new Settings { StartMinimized = true, MinimizeToTray = false }, false);
            result["start_minimized_without_window"] = !view.IsVisible && tray!.Visible;
            ((Forms.ToolStripMenuItem)tray!.ContextMenuStrip!.Items[0]).PerformClick();
            result["restore_after_minimized_start"] = view.IsVisible && view.WindowState == WindowState.Normal;
            view.Hide();
            PresentStartup(new Settings(), true);
            result["explicit_background_without_window"] = !view.IsVisible && tray.Visible;
            PresentStartup(new Settings(), false);
            result["normal_start_shows_window"] = view.IsVisible;
            var sharingPhone = new Device { Serial = "sharing-phone", State = "device", Trusted = true, PhoneSharingMessage = "USB tethering is on" };
            var otherPhone = new Device { Serial = "other-phone", State = "device" };
            view.Apply(new Snapshot { Devices = new() { sharingPhone, otherPhone } });
            result["sharing_phone_uses_its_own_mode"] = !view.ConnectButton.IsEnabled && view.SharingButton.IsEnabled && Equals(view.SharingButton.Content, UiText.Get("UsePcInternet"));
            view.DeviceSelector.SelectedItem = otherPhone;
            result["other_phone_can_connect"] = view.ConnectButton.IsEnabled && !view.SharingButton.IsEnabled && Equals(view.SharingButton.Content, UiText.Get("UsePhoneInternet"));
            // A probe color no theme uses checks that the label inherits the button color, also in contrast themes.
            var probeInk = Color.FromRgb(1, 2, 3);
            view.ConnectButton.Foreground = new SolidColorBrush(probeInk);
            view.UpdateLayout();
            var buttonLabelInk = FindTextBlock(view.ConnectButton)?.Foreground as SolidColorBrush;
            result["primary_text_uses_button_color"] = view.ConnectButton.IsEnabled
                && buttonLabelInk != null && buttonLabelInk.Color == probeInk;
            view.ConnectButton.ClearValue(System.Windows.Controls.Control.ForegroundProperty);
            string firstRunGuidance = string.Format(CultureInfo.CurrentCulture, UiText.Get("FirstRunGuidance"), UiText.Get("TrustAndConnect"));
            bool errorStatesShowGuidance = true;
            foreach (string state in new[] { "adb_unavailable", "security_error", "approval_required", "error", "connecting" })
            {
                view.Apply(new Snapshot { State = state, Message = "Synthetic state check" });
                errorStatesShowGuidance &= view.HeroGuidance.Visibility == Visibility.Visible
                    && view.HeroGuidance.Text.Length > 0
                    && view.HeroGuidance.Text != firstRunGuidance
                    && !view.HeroGuidance.Text.Contains('{');
            }
            result["error_states_show_guidance"] = errorStatesShowGuidance;
            var stableTrusted = new Trusted { Serial = "stable-phone", Model = "Stable phone", Pin = "stable-pin", PairedAt = new DateTime(2026, 1, 1) };
            view.Apply(new Snapshot { Devices = new() { new Device { Serial = "stable-phone", Model = "Stable phone", State = "device", Trusted = true, Pin = "stable-pin" } }, Trusted = new() { stableTrusted } });
            var deviceSource = view.DeviceSelector.ItemsSource;
            var trustedSource = view.TrustedList.ItemsSource;
            // Equal values in a fresh list instance must not replace the items source and lose focus.
            view.Apply(new Snapshot { Devices = new() { new Device { Serial = "stable-phone", Model = "Stable phone", State = "device", Trusted = true, Pin = "stable-pin" } }, Trusted = new() { new Trusted { Serial = "stable-phone", Model = "Stable phone", Pin = "stable-pin", PairedAt = new DateTime(2026, 1, 1) } } });
            result["unchanged_lists_preserve_items_source"] = ReferenceEquals(view.DeviceSelector.ItemsSource, deviceSource) && ReferenceEquals(view.TrustedList.ItemsSource, trustedSource);
            view.Apply(new Snapshot { State = "disconnected", Devices = new() { new Device { Serial = "unauth", State = "unauthorized" } } });
            result["unauthorized_phone_shows_guidance"] = view.HeroGuidance.Visibility == Visibility.Visible && view.HeroGuidance.Text == UiText.Get("DeviceNotReadyGuidance");
            Snapshot TwoPhones(string active) => new()
            {
                Serial = active,
                Devices = new() { new Device { Serial = "first-phone", State = "device", Trusted = true }, new Device { Serial = "second-phone", State = "device", Trusted = true } }
            };
            string? SelectedSerial() => (view.DeviceSelector.SelectedItem as Device)?.Serial;
            view.Apply(new Snapshot());
            view.Apply(TwoPhones(""));
            view.Apply(TwoPhones("second-phone"));
            result["active_phone_is_selected"] = SelectedSerial() == "second-phone";
            view.DeviceSelector.SelectedIndex = 0;
            view.Apply(TwoPhones("second-phone"));
            result["manual_selection_is_kept"] = SelectedSerial() == "first-phone";
            view.Apply(TwoPhones(""));
            view.Apply(TwoPhones("second-phone"));
            result["retry_keeps_manual_selection"] = SelectedSerial() == "first-phone";
            view.DeviceSelector.SelectedIndex = 1;
            view.Apply(TwoPhones("first-phone"));
            result["newly_active_phone_replaces_manual_selection"] = SelectedSerial() == "first-phone";
            view.Apply(new Snapshot { Devices = new() { new Device { Serial = "second-phone", State = "device", Trusted = true } } });
            view.Apply(TwoPhones(""));
            view.Apply(TwoPhones("first-phone"));
            result["returning_active_phone_is_selected"] = SelectedSerial() == "first-phone";
            var setup = new SetupWindow();
            result["setup_window_uses_palette_resources"] = Equals(setup.Background, FindResource("Surface")) && Equals(setup.Foreground, FindResource("Text"));
            for (int i = 0; i < 30; i++)
                view.Apply(new Snapshot { State = "connected", Message = "Your phone is using this computer's Internet", Serial = "synthetic-device", HostPin = new string('a', 64), Devices = new() { new Device { Serial = "synthetic-device", Model = "Demo Android phone", State = "device", Trusted = true } }, DownloadMbps = 120 + Math.Sin(i * .35) * 60, UploadMbps = 8 + Math.Cos(i * .4) * 3, DownloadBytes = 536870912, UploadBytes = 16777216, UptimeSeconds = 125, ActiveFlows = 12 });
            await Task.Delay(300);
            view.RenderPreview(output);
            view.WindowState = WindowState.Minimized;
            await Task.Delay(100);
            result["minimize_to_tray"] = !view.IsVisible && tray!.Visible;
            ((Forms.ToolStripMenuItem)tray!.ContextMenuStrip!.Items[0]).PerformClick();
            result["restore_window"] = view.IsVisible && view.WindowState == WindowState.Normal;
            result["preview_created"] = File.Exists(output) && new FileInfo(output).Length > 10000;
            exiting = true;
            tray!.Visible = false;
            tray.Dispose();
            trayImage?.Dispose();
            trayImage = null;
            tray = null;
            view.Close();
            File.WriteAllText(Path.ChangeExtension(output, "json"), JsonSerializer.Serialize(result));
            Shutdown(result.Values.All(v => v) ? 0 : 1);
        }
        catch (Exception error) { tray?.Dispose(); File.WriteAllText(Path.ChangeExtension(output, "error.txt"), error.ToString()); Shutdown(1); }
    }
}

public static class UiText
{
    private static readonly System.Resources.ResourceManager Resources = new(
        typeof(UiText).Assembly.GetManifestResourceNames()
            .First(name => name.EndsWith(".Strings.resources", StringComparison.Ordinal))
            .Replace(".resources", "", StringComparison.Ordinal),
        typeof(UiText).Assembly);

    // Reverse table built once: exact English manager text -> Manager* key.
    private static readonly System.Collections.Generic.Dictionary<string, string> ManagerKeysByEnglishText = BuildManagerKeysByEnglishText();

    private static System.Collections.Generic.Dictionary<string, string> BuildManagerKeysByEnglishText()
    {
        var table = new System.Collections.Generic.Dictionary<string, string>();
        var neutral = Resources.GetResourceSet(CultureInfo.GetCultureInfo("en"), true, true);
        if (neutral != null)
        {
            foreach (DictionaryEntry entry in neutral)
            {
                if (entry.Key is string key && key.StartsWith("Manager", StringComparison.Ordinal)
                    && entry.Value is string text)
                    table[text] = key;
            }
        }
        return table;
    }

    public static string Get(string key) =>
        Resources.GetString(key) ?? throw new InvalidOperationException("Missing UI string: " + key);

    // The manager sends fixed English texts; show the localized resource for a
    // known text and leave every other text (including errors built elsewhere) unchanged.
    public static string ManagerMessage(string? text) =>
        text is null ? "" : ManagerKeysByEnglishText.TryGetValue(text, out var key) ? Resources.GetString(key) ?? text : text;

    // The manager's fallback model name is the neutral DeviceDefaultModel text.
    public static string DisplayModel(string model) =>
        string.Equals(model, Resources.GetString("DeviceDefaultModel", CultureInfo.GetCultureInfo("en")), StringComparison.Ordinal)
            ? Get("DeviceDefaultModel")
            : model;

    // Badge strings are stored in upper case: uppercasing at runtime breaks the Turkish dotted I.
    public static string GetStateBadge(string state)
    {
        if (string.IsNullOrEmpty(state))
            return "";
        string? text = StateKey(state) is string key ? Resources.GetString(key) : null;
        return text ?? state.Replace('_', ' ').ToUpperInvariant();
    }

    public static string GetTrayState(string state)
    {
        if (string.IsNullOrEmpty(state))
            return "";
        return StateKey(state) is string key && Resources.GetString(key) is string text
            ? text.ToLower(CultureInfo.CurrentUICulture)
            : state.Replace('_', ' ');
    }

    public static bool TurkishResourcesComplete()
    {
        // The resource sets are cached by the ResourceManager; disposing them would close the shared sets.
        // createIfNotExists loads the set; for tr, parents are not tried, so a missing Turkish set fails here.
        var neutral = Resources.GetResourceSet(CultureInfo.GetCultureInfo("en"), true, true);
        var turkish = Resources.GetResourceSet(CultureInfo.GetCultureInfo("tr"), true, false);
        if (neutral == null || turkish == null)
            return false;
        foreach (DictionaryEntry entry in neutral)
        {
            if (entry.Key is not string key || entry.Value is not string neutralText)
                continue;
            if (turkish.GetObject(key) is not string turkishText)
                return false;
            // The version must not go stale in one language after a release bump.
            if (key == "VersionLabel" && turkishText != neutralText)
                return false;
            if (!Placeholders(neutralText).SetEquals(Placeholders(turkishText)))
                return false;
        }
        return true;
    }

    public static bool UnsupportedLanguageUsesEnglish() =>
        Resources.GetString("Disconnect", CultureInfo.GetCultureInfo("fi"))
            == Resources.GetString("Disconnect", CultureInfo.GetCultureInfo("en"));

    private static HashSet<string> Placeholders(string text) =>
        Regex.Matches(text, @"\{(\d+(?:,[^}:]+)?(?::[^}]+)?)\}").Select(m => m.Groups[1].Value).ToHashSet();

    private static string? StateKey(string state) => state switch
    {
        "starting" => "StateStarting",
        "disconnected" => "StateDisconnected",
        "connecting" => "StateConnecting",
        "waiting_for_phone" => "StateWaitingForPhone",
        "connected" => "StateConnected",
        "reconnecting" => "StateReconnecting",
        "switching" => "StateSwitching",
        "phone_sharing" => "StatePhoneSharing",
        "approval_required" => "StateApprovalRequired",
        "security_error" => "StateSecurityError",
        "adb_unavailable" => "StateAdbUnavailable",
        "error" => "StateError",
        _ => null
    };
}

public sealed class StringExtension : MarkupExtension
{
    public string Key { get; set; } = "";

    public override object ProvideValue(IServiceProvider serviceProvider) => UiText.Get(Key);
}
