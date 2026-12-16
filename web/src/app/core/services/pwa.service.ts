import { Injectable, signal, computed } from '@angular/core';
import { AppVersionInfo } from '../models/api.models';

export interface BeforeInstallPromptEvent extends Event {
  readonly platforms: string[];
  readonly userChoice: Promise<{
    outcome: 'accepted' | 'dismissed';
    platform: string;
  }>;
  prompt(): Promise<void>;
}

const VERSION_POLL_INTERVAL_MS = 60_000;
const SW_OPT_IN_KEY = 'jynko_git_sw_enabled';

@Injectable({
  providedIn: 'root'
})
export class PwaService {
  private deferredPrompt: BeforeInstallPromptEvent | null = null;
  private swRegistration: ServiceWorkerRegistration | null = null;
  private pollTimer: ReturnType<typeof setInterval> | null = null;
  private lastAnnouncedKey = '';

  readonly canInstall = signal<boolean>(false);
  readonly isInstalled = signal<boolean>(false);
  readonly isStandalone = signal<boolean>(false);
  readonly swEnabled = signal<boolean>(false);
  readonly isOnline = signal<boolean>(typeof navigator !== 'undefined' ? navigator.onLine : true);

  // Version & update tracking signals
  readonly currentVersion = signal<AppVersionInfo | null>(null);
  readonly latestVersion = signal<AppVersionInfo | null>(null);
  readonly swUpdateReady = signal<boolean>(false);
  readonly dismissedBuildId = signal<string | null>(null);
  readonly checkingUpdate = signal<boolean>(false);
  readonly reloading = signal<boolean>(false);
  readonly lastCheckedAt = signal<Date | null>(null);
  readonly modalOpen = signal<boolean>(false);
  readonly liveAnnouncement = signal<string>('');

  readonly isOffline = computed(() => !this.isOnline());

  readonly serverUpdateAvailable = computed(() => {
    const cur = this.currentVersion();
    const latest = this.latestVersion();
    if (!cur || !latest) {
      return false;
    }
    return cur.buildId !== latest.buildId;
  });

  readonly hasPendingUpdate = computed(() => this.serverUpdateAvailable() || this.swUpdateReady());

  readonly updateAvailable = computed(() => {
    if (!this.hasPendingUpdate()) {
      return false;
    }
    const dismissKey = this.dismissedBuildId();
    if (!dismissKey) {
      return true;
    }
    const targetKey = this.latestVersion()?.buildId ?? 'sw-waiting';
    return dismissKey !== targetKey;
  });

  constructor() {
    this.initPwa();
  }

  private initPwa(): void {
    if (typeof window === 'undefined') return;

    const isStandaloneDisplay = window.matchMedia('(display-mode: standalone)').matches ||
      (window.navigator as unknown as { standalone?: boolean }).standalone === true;
    this.isStandalone.set(isStandaloneDisplay);

    window.addEventListener('online', () => {
      this.isOnline.set(true);
      void this.checkForUpdates(false);
    });
    window.addEventListener('offline', () => this.isOnline.set(false));

    window.addEventListener('beforeinstallprompt', (e: Event) => {
      e.preventDefault();
      this.deferredPrompt = e as BeforeInstallPromptEvent;
      this.canInstall.set(true);
    });

    window.addEventListener('appinstalled', () => {
      this.deferredPrompt = null;
      this.canInstall.set(false);
      this.isInstalled.set(true);
    });

    document.addEventListener('visibilitychange', () => {
      if (document.visibilityState === 'visible' && this.isOnline()) {
        void this.checkForUpdates(false);
      }
    });

    if (window.localStorage?.getItem(SW_OPT_IN_KEY) === 'true') {
      this.registerServiceWorker();
    }
    void this.checkForUpdates(false);

    this.pollTimer = setInterval(() => {
      if (typeof document !== 'undefined' && document.visibilityState === 'visible' && this.isOnline()) {
        void this.checkForUpdates(false);
      }
    }, VERSION_POLL_INTERVAL_MS);
  }

  enableServiceWorker(): void {
    if (typeof window === 'undefined' || !('serviceWorker' in navigator)) return;
    try {
      window.localStorage?.setItem(SW_OPT_IN_KEY, 'true');
    } catch {
      // ignore storage errors
    }
    this.registerServiceWorker();
  }

  async disableServiceWorker(): Promise<void> {
    if (typeof window === 'undefined') return;
    try {
      window.localStorage?.removeItem(SW_OPT_IN_KEY);
      if ('serviceWorker' in navigator) {
        const regs = await navigator.serviceWorker.getRegistrations();
        await Promise.all(regs.map((r) => r.unregister()));
      }
    } catch {
      // ignore unregister errors
    }
    this.swRegistration = null;
    this.swEnabled.set(false);
    this.swUpdateReady.set(false);
  }

  private registerServiceWorker(): void {
    if (!('serviceWorker' in navigator)) return;

    const doRegister = () => {
      navigator.serviceWorker.register('/sw.js', { scope: '/' })
        .then((registration) => {
          this.swRegistration = registration;
          this.swEnabled.set(true);

          if (registration.waiting && navigator.serviceWorker.controller) {
            this.markSwUpdateReady();
          }

          registration.addEventListener('updatefound', () => {
            const newWorker = registration.installing;
            if (!newWorker) return;
            newWorker.addEventListener('statechange', () => {
              if (newWorker.state === 'installed' && navigator.serviceWorker.controller) {
                this.markSwUpdateReady();
                void this.checkForUpdates(false);
              }
            });
          });
        })
        .catch((err) => {
          console.warn('[PWA] Service Worker registration failed:', err);
        });
    };

    if (document.readyState === 'complete') {
      doRegister();
    } else {
      window.addEventListener('load', doRegister, { once: true });
    }
  }

  private markSwUpdateReady(): void {
    this.swUpdateReady.set(true);
    this.announceUpdateIfNeeded();
  }

  /**
   * Called passively by the HTTP interceptor on every `/api/v1/*` response header
   * so deployments are detected immediately during normal navigation without waiting for the poll timer.
   */
  observeServerHeaders(version: string | null, buildId: string | null): void {
    const cleanVer = version?.trim() || '';
    const cleanBuildId = buildId?.trim() || '';
    if (!cleanVer || !cleanBuildId) {
      return;
    }

    const cur = this.currentVersion();
    if (!cur) {
      const derivedCommit = cleanBuildId.includes('+') ? cleanBuildId.split('+')[1] : 'dev';
      const initial: AppVersionInfo = {
        version: cleanVer,
        commit: derivedCommit,
        buildId: cleanBuildId
      };
      this.currentVersion.set(initial);
      this.latestVersion.set(initial);
      return;
    }

    if (cleanBuildId !== cur.buildId && compareSemver(cleanVer, cur.version) >= 0) {
      const existingLatest = this.latestVersion();
      if (!existingLatest || existingLatest.buildId !== cleanBuildId) {
        const derivedCommit = cleanBuildId.includes('+') ? cleanBuildId.split('+')[1] : '';
        this.recordIncomingVersion({
          version: cleanVer,
          commit: derivedCommit,
          buildId: cleanBuildId
        });
        // Fetch full build metadata (commit / buildTime) in the background
        void this.fetchServerVersion();
      }
    }
  }

  async checkForUpdates(manual = false): Promise<void> {
    if (typeof window === 'undefined' || !this.isOnline()) return;

    if (manual) {
      this.checkingUpdate.set(true);
    }
    try {
      if (this.swRegistration) {
        await this.swRegistration.update().catch(() => undefined);
        if (this.swRegistration.waiting && navigator.serviceWorker?.controller) {
          this.markSwUpdateReady();
        }
      }
      await this.fetchServerVersion();
      this.lastCheckedAt.set(new Date());
      if (manual && this.hasPendingUpdate()) {
        this.dismissedBuildId.set(null);
      }
    } finally {
      if (manual) {
        this.checkingUpdate.set(false);
      }
    }
  }

  private async fetchServerVersion(): Promise<void> {
    if (typeof window === 'undefined' || typeof fetch === 'undefined') return;
    try {
      const res = await fetch('/api/v1/version', {
        method: 'GET',
        credentials: 'same-origin',
        cache: 'no-store',
        headers: {
          Accept: 'application/json',
          'Cache-Control': 'no-cache',
          'X-Requested-With': 'XMLHttpRequest'
        }
      });
      if (!res.ok) {
        return;
      }
      const info = (await res.json()) as AppVersionInfo;
      if (info && info.version && info.buildId) {
        this.recordIncomingVersion(info);
      }
    } catch {
      // Ignore transient network or offline errors during background polling
    }
  }

  private recordIncomingVersion(incoming: AppVersionInfo): void {
    const cur = this.currentVersion();
    if (!cur) {
      this.currentVersion.set(incoming);
      this.latestVersion.set(incoming);
      return;
    }

    // If currentVersion was seeded from headers without buildTime, enrich it when buildId matches
    if (incoming.buildId === cur.buildId) {
      if (incoming.buildTime && !cur.buildTime) {
        this.currentVersion.set(incoming);
        if (this.latestVersion()?.buildId === cur.buildId) {
          this.latestVersion.set(incoming);
        }
      }
      return;
    }

    // Ignore older draining Cloud Run revisions during gradual rollouts
    if (compareSemver(incoming.version, cur.version) < 0) {
      return;
    }
    const prevLatest = this.latestVersion();
    if (prevLatest && prevLatest.buildId !== cur.buildId && compareSemver(incoming.version, prevLatest.version) < 0) {
      return;
    }

    this.latestVersion.set(incoming);
    this.announceUpdateIfNeeded();
  }

  private announceUpdateIfNeeded(): void {
    if (this.modalOpen()) {
      return;
    }
    const latest = this.latestVersion();
    const cur = this.currentVersion();
    const key = latest && cur && latest.buildId !== cur.buildId ? latest.buildId : (this.swUpdateReady() ? 'sw-waiting' : '');
    if (!key || key === this.lastAnnouncedKey) {
      return;
    }
    this.lastAnnouncedKey = key;
    if (latest && cur && latest.buildId !== cur.buildId) {
      this.liveAnnouncement.set(`New version v${latest.version} of jynko Git Server is available.`);
    } else {
      this.liveAnnouncement.set('An updated version of jynko Git Server is ready.');
    }
  }

  dismissUpdate(): void {
    const targetKey = this.latestVersion()?.buildId ?? (this.swUpdateReady() ? 'sw-waiting' : null);
    if (targetKey) {
      this.dismissedBuildId.set(targetKey);
    }
  }

  async promptInstall(): Promise<boolean> {
    if (!this.deferredPrompt) {
      return false;
    }
    await this.deferredPrompt.prompt();
    const choice = await this.deferredPrompt.userChoice;
    this.deferredPrompt = null;
    this.canInstall.set(false);
    return choice.outcome === 'accepted';
  }

  /**
   * User-initiated refresh (pull-to-refresh gesture or header refresh button).
   * Standalone PWAs have no browser reload control, so this is the only way for the user
   * to pick up a new deployment and fresh data. When a newer build or a waiting service worker
   * is detected, caches are cleared and the new worker is activated; otherwise a plain reload is
   * enough because navigations are network-first in `sw.js`.
   */
  async refreshApp(): Promise<void> {
    if (typeof window === 'undefined' || this.reloading()) return;

    if (!this.isOnline()) {
      this.liveAnnouncement.set('You are offline. Reconnect to refresh jynko Git Server.');
      return;
    }

    this.reloading.set(true);
    this.liveAnnouncement.set('Refreshing jynko Git Server…');

    try {
      await withTimeout(this.checkForUpdates(false), 3_000);
    } catch {
      // Ignore update-check failures; a plain reload still fetches fresh data
    }

    if (this.hasPendingUpdate()) {
      this.reloading.set(false);
      await this.applyUpdate();
      return;
    }

    window.location.reload();
  }

  async applyUpdate(): Promise<void> {
    if (typeof window === 'undefined' || this.reloading()) return;
    this.reloading.set(true);

    try {
      // Clear stale jynko shell caches so fresh index.html and hashed bundles are guaranteed
      if ('caches' in window) {
        const keys = await caches.keys().catch(() => [] as string[]);
        await Promise.all(
          keys.filter((k) => k.startsWith('jynko-shell-')).map((k) => caches.delete(k))
        ).catch(() => undefined);
      }

      if ('serviceWorker' in navigator) {
        const reg = this.swRegistration ?? (await navigator.serviceWorker.getRegistration().catch(() => undefined));
        if (reg?.waiting) {
          let reloaded = false;
          const doReload = () => {
            if (!reloaded) {
              reloaded = true;
              window.location.reload();
            }
          };
          navigator.serviceWorker.addEventListener('controllerchange', doReload, { once: true });
          reg.waiting.postMessage({ action: 'SKIP_WAITING' });
          setTimeout(doReload, 700);
          return;
        }
      }
    } catch {
      // Fallback directly to reload below
    }

    window.location.reload();
  }
}

function withTimeout<T>(promise: Promise<T>, ms: number): Promise<T | void> {
  return Promise.race([
    promise,
    new Promise<void>((resolve) => setTimeout(resolve, ms))
  ]);
}

function compareSemver(a: string, b: string): number {
  const parse = (v: string): number[] =>
    v
      .replace(/^v/i, '')
      .split('-')[0]
      .split('+')[0]
      .split('.')
      .map((n) => Number.parseInt(n, 10) || 0);

  const pa = parse(a);
  const pb = parse(b);
  const len = Math.max(pa.length, pb.length, 3);
  for (let i = 0; i < len; i++) {
    const da = pa[i] ?? 0;
    const db = pb[i] ?? 0;
    if (da !== db) {
      return da > db ? 1 : -1;
    }
  }
  return 0;
}
