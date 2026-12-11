package dev.usbreverse.lab;

import android.app.Activity;
import android.content.Intent;
import android.os.Bundle;

/**
 * Exported only with android.permission.DUMP: ordinary apps cannot supply tunnel configuration.
 * The desktop uses this when DiagnosticsProvider could not start the VPN, for example before VPN approval.
 */
public final class ProvisionActivity extends Activity {
 @Override public void onCreate(Bundle state){super.onCreate(state);provision();}
 @Override protected void onNewIntent(Intent intent){super.onNewIntent(intent);setIntent(intent);provision();}
 private void provision(){
  String encoded=getIntent().getStringExtra("config");
  // Android may restore this transient activity after a package update.
  if(encoded!=null&&Provisioning.APPROVAL_REQUIRED.equals(Provisioning.connect(this,encoded)))startActivity(new Intent(this,MainActivity.class).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK));
  finish();
 }
}
