package dev.usbreverse.lab;

import android.app.Activity;
import android.app.AlertDialog;
import android.content.Intent;
import android.net.Uri;
import android.widget.ScrollView;
import android.widget.TextView;
import java.io.ByteArrayOutputStream;
import java.io.InputStream;
import java.nio.charset.StandardCharsets;

/** Makes the GPL notices and corresponding-source location visible in the app. */
final class AboutDialog {
    static void show(Activity activity) {
        new AlertDialog.Builder(activity)
                .setTitle(R.string.about_title)
                .setMessage(R.string.about_message)
                .setPositiveButton(R.string.about_view_license, (dialog, which) -> license(activity))
                .setNeutralButton(
                        R.string.about_source_code,
                        (dialog, which) ->
                                activity.startActivity(
                                        new Intent(
                                                Intent.ACTION_VIEW,
                                                Uri.parse(
                                                        activity.getString(
                                                                R.string.about_source_url)))))
                .setNegativeButton(R.string.about_close, null)
                .show();
    }

    private static int dp(Activity activity, int value) {
        return Math.round(value * activity.getResources().getDisplayMetrics().density);
    }

    private static void license(Activity activity) {
        try (InputStream stream = activity.getAssets().open("LICENSE")) {
            ByteArrayOutputStream bytes = new ByteArrayOutputStream();
            byte[] block = new byte[4096];
            int count;
            while ((count = stream.read(block)) >= 0) bytes.write(block, 0, count);
            TextView text = new TextView(activity);
            text.setText(new String(bytes.toByteArray(), StandardCharsets.UTF_8));
            text.setTextIsSelectable(true);
            text.setPadding(dp(activity, 24), dp(activity, 16), dp(activity, 24), dp(activity, 16));
            ScrollView scroll = new ScrollView(activity);
            scroll.addView(text);
            new AlertDialog.Builder(activity)
                    .setTitle(R.string.about_license_title)
                    .setView(scroll)
                    .setPositiveButton(R.string.about_close, null)
                    .show();
        } catch (Exception error) {
            new AlertDialog.Builder(activity)
                    .setMessage(R.string.about_license_fallback)
                    .setPositiveButton(R.string.about_close, null)
                    .show();
        }
    }
}
