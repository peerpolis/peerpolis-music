package org.peerpolis.music;

import android.app.Notification;
import android.app.NotificationChannel;
import android.app.NotificationManager;
import android.app.PendingIntent;
import android.app.Service;
import android.content.Context;
import android.content.Intent;
import android.content.pm.ServiceInfo;
import android.os.Build;
import android.os.IBinder;
import android.os.PowerManager;

/**
 * Android Foreground Service keeping Qt Multimedia audio playback and the embedded
 * peerpolis/pkg/node reciprocal group/public seeding engine alive when the screen locks.
 */
public class PeerPolisForegroundService extends Service {
    public static final String CHANNEL_ID = "peerpolis_music_playback";
    private static final int NOTIFICATION_ID = 17420;
    private static final String ACTION_START = "org.peerpolis.music.action.START";
    private static final String ACTION_UPDATE = "org.peerpolis.music.action.UPDATE";
    private static final String ACTION_STOP = "org.peerpolis.music.action.STOP";
    private static final String EXTRA_TITLE = "title";
    private static final String EXTRA_ARTIST = "artist";

    private PowerManager.WakeLock wakeLock;
    private String currentTitle = "PeerPolis Music";
    private String currentSubtitle = "Streaming & reciprocal PeerPolis seeding active";

    public static void startService(Context context) {
        if (context == null) {
            return;
        }
        Intent intent = new Intent(context, PeerPolisForegroundService.class);
        intent.setAction(ACTION_START);
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O) {
            context.startForegroundService(intent);
        } else {
            context.startService(intent);
        }
    }

    public static void updateNowPlaying(Context context, String title, String artist) {
        if (context == null) {
            return;
        }
        Intent intent = new Intent(context, PeerPolisForegroundService.class);
        intent.setAction(ACTION_UPDATE);
        intent.putExtra(EXTRA_TITLE, title != null ? title : "");
        intent.putExtra(EXTRA_ARTIST, artist != null ? artist : "");
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O) {
            context.startForegroundService(intent);
        } else {
            context.startService(intent);
        }
    }

    public static void stopService(Context context) {
        if (context == null) {
            return;
        }
        Intent intent = new Intent(context, PeerPolisForegroundService.class);
        intent.setAction(ACTION_STOP);
        context.stopService(intent);
    }

    @Override
    public void onCreate() {
        super.onCreate();
        ensureNotificationChannel();
        PowerManager pm = (PowerManager) getSystemService(Context.POWER_SERVICE);
        if (pm != null) {
            wakeLock = pm.newWakeLock(PowerManager.PARTIAL_WAKE_LOCK, "PeerPolisMusic::PlaybackAndSeeding");
            wakeLock.setReferenceCounted(false);
        }
    }

    @Override
    public int onStartCommand(Intent intent, int flags, int startId) {
        String action = intent != null ? intent.getAction() : ACTION_START;
        if (ACTION_STOP.equals(action)) {
            stopSelf();
            return START_NOT_STICKY;
        }

        if (ACTION_UPDATE.equals(action) && intent != null) {
            String title = intent.getStringExtra(EXTRA_TITLE);
            String artist = intent.getStringExtra(EXTRA_ARTIST);
            if (title != null && !title.trim().isEmpty()) {
                currentTitle = title.trim();
                currentSubtitle = (artist != null && !artist.trim().isEmpty())
                    ? artist.trim() + " • PeerPolis Seeding Active"
                    : "PeerPolis Seeding Active";
            } else {
                currentTitle = "PeerPolis Music";
                currentSubtitle = "Streaming & reciprocal PeerPolis seeding active";
            }
        }

        if (wakeLock != null && !wakeLock.isHeld()) {
            wakeLock.acquire(12L * 60L * 60L * 1000L);
        }

        Notification notification = buildNotification(currentTitle, currentSubtitle);
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.Q) {
            int serviceTypes = ServiceInfo.FOREGROUND_SERVICE_TYPE_MEDIA_PLAYBACK
                | ServiceInfo.FOREGROUND_SERVICE_TYPE_DATA_SYNC;
            startForeground(NOTIFICATION_ID, notification, serviceTypes);
        } else {
            startForeground(NOTIFICATION_ID, notification);
        }

        return START_STICKY;
    }

    @Override
    public void onDestroy() {
        if (wakeLock != null && wakeLock.isHeld()) {
            wakeLock.release();
        }
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.N) {
            stopForeground(STOP_FOREGROUND_REMOVE);
        } else {
            stopForeground(true);
        }
        super.onDestroy();
    }

    @Override
    public IBinder onBind(Intent intent) {
        return null;
    }

    private void ensureNotificationChannel() {
        if (Build.VERSION.SDK_INT < Build.VERSION_CODES.O) {
            return;
        }
        NotificationManager nm = (NotificationManager) getSystemService(Context.NOTIFICATION_SERVICE);
        if (nm == null) {
            return;
        }
        NotificationChannel channel = new NotificationChannel(
            CHANNEL_ID,
            "PeerPolis Music Playback",
            NotificationManager.IMPORTANCE_LOW
        );
        channel.setDescription("Keeps audio streaming and reciprocal PeerPolis group seeding active.");
        channel.setShowBadge(false);
        nm.createNotificationChannel(channel);
    }

    private Notification buildNotification(String title, String subtitle) {
        Intent launchIntent = getPackageManager().getLaunchIntentForPackage(getPackageName());
        PendingIntent contentIntent = null;
        if (launchIntent != null) {
            int piFlags = PendingIntent.FLAG_UPDATE_CURRENT;
            if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.M) {
                piFlags |= PendingIntent.FLAG_IMMUTABLE;
            }
            contentIntent = PendingIntent.getActivity(this, 0, launchIntent, piFlags);
        }

        Notification.Builder builder = (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O)
            ? new Notification.Builder(this, CHANNEL_ID)
            : new Notification.Builder(this);

        builder
            .setContentTitle(title)
            .setContentText(subtitle)
            .setSmallIcon(android.R.drawable.ic_media_play)
            .setOngoing(true)
            .setOnlyAlertOnce(true);

        if (contentIntent != null) {
            builder.setContentIntent(contentIntent);
        }

        return builder.build();
    }
}
