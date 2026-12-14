package dev.usbreverse.lab;

import android.content.Context;
import android.content.Intent;
import android.content.SharedPreferences;
import android.net.VpnService;
import android.util.Base64;
import java.nio.charset.StandardCharsets;

/** Stores a tunnel configuration and starts the VPN for the shell-protected entry points, which check the caller. */
final class Provisioning {
 static final String STARTED="started",SUPPRESSED="suppressed",APPROVAL_REQUIRED="approval_required",FAILED="failed";

 static String connect(Context context,String encoded){
  String phase="parse";
  try{
   if(encoded==null||encoded.length()>4096)throw new IllegalArgumentException();
   phase="decode";String json=new String(Base64.decode(encoded,Base64.DEFAULT),StandardCharsets.UTF_8);phase="validate";ConnectionConfig config=new ConnectionConfig(json);
   SharedPreferences preferences=context.getSharedPreferences("secure_connection",Context.MODE_PRIVATE);
   boolean suppressed=ConnectionPolicy.suppressBackground(config.background,preferences.getBoolean("manual_stop",false),preferences.getString("attach_id",""),config.attachId);
   phase="store";
   if(!preferences.edit().putString("config",json).putString("attach_id",config.attachId).putBoolean("manual_stop",suppressed).commit())throw new IllegalStateException();
   // A stored configuration replaces an earlier setup error, which would otherwise stay on screen.
   SharedPreferences status=context.getSharedPreferences("status",Context.MODE_PRIVATE);if("configuration_error".equals(status.getString("state","")))status.edit().putString("state","disconnected").remove("last_error").apply();
   if(suppressed)return SUPPRESSED;
   phase="start_service";
   if(VpnService.prepare(context)!=null)return APPROVAL_REQUIRED;
   context.startForegroundService(new Intent(context,UsbVpnService.class).setAction("connect"));
   return STARTED;
  }catch(Exception error){
   context.getSharedPreferences("status",Context.MODE_PRIVATE).edit().putString("state","configuration_error").putString("last_error",(error instanceof ConnectionConfig.InvalidField)?"Invalid field: "+((ConnectionConfig.InvalidField)error).field:error.getClass().getSimpleName()).putString("phase",phase).apply();
   return FAILED;
  }
 }

 static String stop(Context context){
  // Android refuses a background start when no VPN service is running, so there is nothing to stop.
  try{context.startService(new Intent(context,UsbVpnService.class).setAction("stop_remote"));return "stopped";}catch(IllegalStateException idle){return "idle";}
 }
}
