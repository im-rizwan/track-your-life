/**
 * Turns a raw User-Agent into something a person can recognise in a "signed-in
 * devices" list.
 *
 * Muhasabah apps identify themselves as
 *
 *     Muhasabah/<appVersion> (<device>; <OS name> <OS version>)
 *     e.g.  Muhasabah/1.0 (iPhone; iOS 18)
 *           Muhasabah/1.2 (Pixel 8; Android 15)
 *
 * which is shown as "iPhone · iOS 18". Browsers are shown as "Chrome on
 * Windows". Anything else (e.g. a bare "okhttp/4.12") is "Unknown device".
 */

export interface DeviceInfo {
  deviceName: string;
  appVersion: string | null;
}

const UNKNOWN: DeviceInfo = { deviceName: 'Unknown device', appVersion: null };

// Muhasabah/1.0 (iPhone; iOS 18)
const APP_UA = /^Muhasabah\/(\S+)\s*\(([^;()]{1,60});\s*([^()]{1,60})\)/;

const osFromBrowserUa = (ua: string): string | null => {
  if (/iPhone|iPad|iPod/.test(ua)) return 'iOS';
  if (/Android/.test(ua)) return 'Android';
  if (/Windows/.test(ua)) return 'Windows';
  if (/Mac OS X|Macintosh/.test(ua)) return 'macOS';
  if (/CrOS/.test(ua)) return 'ChromeOS';
  if (/Linux|X11/.test(ua)) return 'Linux';
  return null;
};

const browserFromUa = (ua: string): string | null => {
  // Order matters: Edge and Opera also say "Chrome", Chrome also says "Safari"
  if (/Edg(e|A|iOS)?\//.test(ua)) return 'Edge';
  if (/OPR\/|Opera/.test(ua)) return 'Opera';
  if (/SamsungBrowser\//.test(ua)) return 'Samsung Internet';
  if (/Firefox\/|FxiOS\//.test(ua)) return 'Firefox';
  if (/Chrome\/|CriOS\//.test(ua)) return 'Chrome';
  if (/Safari\//.test(ua) && /Version\//.test(ua)) return 'Safari';
  return null;
};

const clean = (value: string): string => value.replace(/\s+/g, ' ').trim();

export const describeDevice = (userAgent: string | null | undefined): DeviceInfo => {
  if (!userAgent) return UNKNOWN;

  const app = APP_UA.exec(userAgent);
  if (app) {
    const [, appVersion, device, os] = app;
    return {
      deviceName: `${clean(device as string)} · ${clean(os as string)}`,
      appVersion: appVersion as string,
    };
  }

  const browser = browserFromUa(userAgent);
  const os = osFromBrowserUa(userAgent);
  if (browser && os) return { deviceName: `${browser} on ${os}`, appVersion: null };
  if (browser) return { deviceName: browser, appVersion: null };

  return UNKNOWN;
};
