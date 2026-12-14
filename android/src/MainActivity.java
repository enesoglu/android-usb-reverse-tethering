package dev.usbreverse.lab;

import android.app.Activity;
import android.content.Intent;
import android.graphics.Color;
import android.graphics.Typeface;
import android.graphics.drawable.GradientDrawable;
import android.net.VpnService;
import android.os.Build;
import android.os.Bundle;
import android.os.Handler;
import android.os.Looper;
import android.provider.Settings;
import android.view.View;
import android.view.WindowInsets;
import android.view.WindowInsetsController;
import android.widget.Button;
import android.widget.LinearLayout;
import android.widget.ScrollView;
import android.widget.TextView;

/** Public launcher. Configuration and auto-start extras are intentionally ignored. */
public final class MainActivity extends Activity {
    private final Handler handler = new Handler(Looper.getMainLooper());
    private TextView state;
    private TextView details;
    private Button connect;

    private int dp(int value) {
        return Math.round(value * getResources().getDisplayMetrics().density);
    }

    private TextView text(int resId, int size, int color) {
        TextView view = new TextView(this);
        view.setText(resId);
        view.setTextSize(size);
        view.setTextColor(color);
        return view;
    }

    private Button button(int textRes, int descriptionRes) {
        Button view = new Button(this);
        view.setText(textRes);
        view.setContentDescription(getString(descriptionRes));
        view.setMinimumHeight(dp(48));
        return view;
    }

    private LinearLayout.LayoutParams buttonParams(int topMarginDp) {
        LinearLayout.LayoutParams params =
                new LinearLayout.LayoutParams(
                        LinearLayout.LayoutParams.MATCH_PARENT,
                        LinearLayout.LayoutParams.WRAP_CONTENT);
        params.topMargin = dp(topMarginDp);
        return params;
    }

    private String stateLabel(String current) {
        switch (current) {
            case "disconnected":
                return getString(R.string.main_state_disconnected);
            case "connecting":
                return getString(R.string.main_state_connecting);
            case "connected":
                return getString(R.string.main_state_connected);
            case "failed":
                return getString(R.string.main_state_failed);
            case "configuration_error":
                return getString(R.string.main_state_configuration_error);
            default:
                return getString(R.string.main_state_unknown);
        }
    }

    private String detailsText(String current, boolean configured, boolean hasError) {
        if ("connected".equals(current)) {
            return getString(R.string.main_details_connected);
        }
        if ("connecting".equals(current)) {
            return getString(R.string.main_details_connecting);
        }
        if ("configuration_error".equals(current)) {
            return getString(R.string.main_details_configuration_error);
        }
        if (!configured) {
            return getString(R.string.main_details_needs_setup);
        }
        // The service reports disconnected right after a failure and keeps the error until the next attempt.
        if ("failed".equals(current) || ("disconnected".equals(current) && hasError)) {
            return getString(R.string.main_details_failed);
        }
        if ("disconnected".equals(current)) {
            return getString(R.string.main_details_disconnected);
        }
        return getString(R.string.main_details_unknown);
    }

    private final Runnable refresh =
            new Runnable() {
                @Override
                public void run() {
                    android.content.SharedPreferences status =
                            getSharedPreferences("status", MODE_PRIVATE);
                    String current = status.getString("state", "disconnected");
                    if (current == null) {
                        current = "disconnected";
                    }
                    String label = stateLabel(current);
                    // Screen readers announce every update of a live region, so skip unchanged text.
                    if (!label.contentEquals(state.getText())) {
                        state.setText(label);
                    }

                    boolean configured = true;
                    try {
                        ConnectionConfig.load(MainActivity.this);
                    } catch (Exception error) {
                        configured = false;
                    }
                    connect.setEnabled(configured);
                    connect.setAlpha(configured ? 1f : .45f);
                    String connectDescription =
                            getString(
                                    configured
                                            ? R.string.main_connect_cd
                                            : R.string.main_connect_cd_unavailable);
                    CharSequence currentDescription = connect.getContentDescription();
                    if (currentDescription == null
                            || !connectDescription.contentEquals(currentDescription)) {
                        connect.setContentDescription(connectDescription);
                    }

                    String error = status.getString("last_error", "");
                    boolean hasError = error != null && !error.isEmpty();
                    String fullDetails = detailsText(current, configured, hasError);
                    if (hasError) {
                        fullDetails += "\n" + getString(R.string.main_error_format, error);
                    }
                    if (!fullDetails.contentEquals(details.getText())) {
                        details.setText(fullDetails);
                    }
                    handler.postDelayed(this, 1000);
                }
            };

    @Override
    public void onCreate(Bundle saved) {
        super.onCreate(saved);

        LinearLayout layout = new LinearLayout(this);
        layout.setOrientation(LinearLayout.VERTICAL);
        layout.setBackgroundColor(Color.rgb(13, 20, 31));
        layout.setPadding(dp(28), dp(36), dp(28), dp(24));

        TextView eyebrow = text(R.string.main_eyebrow, 12, Color.rgb(66, 211, 178));
        layout.addView(eyebrow);

        TextView title = text(R.string.main_title, 36, Color.WHITE);
        title.setTypeface(Typeface.DEFAULT, Typeface.BOLD);
        title.setAccessibilityHeading(true);
        title.setPadding(0, dp(12), 0, dp(36));
        layout.addView(title);

        state = text(R.string.main_state_disconnected, 20, Color.rgb(66, 211, 178));
        state.setAccessibilityLiveRegion(View.ACCESSIBILITY_LIVE_REGION_POLITE);
        layout.addView(state);

        details = text(R.string.main_details_disconnected, 16, Color.rgb(159, 176, 198));
        details.setPadding(0, dp(16), 0, dp(36));
        layout.addView(details);

        connect = button(R.string.main_connect, R.string.main_connect_cd);
        connect.setMinimumHeight(dp(56));
        connect.setTextColor(Color.rgb(8, 31, 27));
        GradientDrawable fill = new GradientDrawable();
        fill.setColor(Color.rgb(66, 211, 178));
        fill.setCornerRadius(dp(14));
        connect.setBackground(fill);
        // Keep scaled, multi-line text off the 14dp rounded corners.
        connect.setPadding(dp(16), dp(12), dp(16), dp(12));
        layout.addView(
                connect,
                new LinearLayout.LayoutParams(
                        LinearLayout.LayoutParams.MATCH_PARENT,
                        LinearLayout.LayoutParams.WRAP_CONTENT));
        connect.setOnClickListener(
                view -> {
                    Intent permission = VpnService.prepare(this);
                    if (permission != null) {
                        startActivityForResult(permission, 100);
                    } else {
                        startVpn();
                    }
                });

        Button stop = button(R.string.main_disconnect, R.string.main_disconnect_cd);
        layout.addView(stop, buttonParams(12));
        stop.setOnClickListener(
                view -> {
                    android.content.SharedPreferences status =
                            getSharedPreferences("status", MODE_PRIVATE);
                    // A stop ends the failed attempt, so its error no longer applies. Setup errors stay.
                    if (!"configuration_error".equals(status.getString("state", ""))) {
                        status.edit().remove("last_error").apply();
                    }
                    startService(new Intent(this, UsbVpnService.class).setAction("stop"));
                    // Show a cleared error right away instead of waiting for the next tick.
                    handler.removeCallbacks(refresh);
                    handler.post(refresh);
                });

        Button vpnSettings = button(R.string.main_vpn_settings, R.string.main_vpn_settings_cd);
        layout.addView(vpnSettings, buttonParams(12));
        vpnSettings.setOnClickListener(
                view -> startActivity(new Intent(Settings.ACTION_VPN_SETTINGS)));

        Button about = button(R.string.main_about, R.string.main_about_cd);
        layout.addView(about, buttonParams(12));
        about.setOnClickListener(view -> AboutDialog.show(this));

        TextView hint = text(R.string.main_hint, 13, Color.rgb(135, 153, 178));
        hint.setPadding(0, dp(24), 0, 0);
        layout.addView(hint);

        // Scroll so enlarged text and long translations stay reachable on short screens.
        ScrollView scroll = new ScrollView(this);
        scroll.setBackgroundColor(Color.rgb(13, 20, 31));
        scroll.setFillViewport(true);
        scroll.setOnApplyWindowInsetsListener(
                (view, insets) -> {
                    // Target SDK 35 and later draws edge to edge, so side bars and cutouts need room too.
                    if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.R) {
                        android.graphics.Insets bars =
                                insets.getInsets(
                                        WindowInsets.Type.systemBars()
                                                | WindowInsets.Type.displayCutout());
                        view.setPadding(bars.left, bars.top, bars.right, bars.bottom);
                    } else {
                        view.setPadding(
                                insets.getSystemWindowInsetLeft(),
                                insets.getSystemWindowInsetTop(),
                                insets.getSystemWindowInsetRight(),
                                insets.getSystemWindowInsetBottom());
                    }
                    return insets;
                });
        scroll.addView(
                layout,
                new ScrollView.LayoutParams(
                        ScrollView.LayoutParams.MATCH_PARENT,
                        ScrollView.LayoutParams.WRAP_CONTENT));
        setContentView(scroll);
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.R) {
            WindowInsetsController controller = getWindow().getInsetsController();
            if (controller != null) {
                // Light icons over the dark background despite Theme.Material.Light.NoActionBar.
                controller.setSystemBarsAppearance(
                        0,
                        WindowInsetsController.APPEARANCE_LIGHT_STATUS_BARS
                                | WindowInsetsController.APPEARANCE_LIGHT_NAVIGATION_BARS);
            }
        } else {
            getWindow().getDecorView().setSystemUiVisibility(0);
        }
    }

    private void startVpn() {
        getSharedPreferences("secure_connection", MODE_PRIVATE)
                .edit()
                .putBoolean("manual_stop", false)
                .apply();
        startForegroundService(new Intent(this, UsbVpnService.class).setAction("connect"));
    }

    @Override
    protected void onActivityResult(int request, int result, Intent data) {
        super.onActivityResult(request, result, data);
        if (request == 100 && result == RESULT_OK) {
            startVpn();
        }
    }

    @Override
    public void onResume() {
        super.onResume();
        handler.post(refresh);
    }

    @Override
    public void onPause() {
        handler.removeCallbacks(refresh);
        super.onPause();
    }
}
