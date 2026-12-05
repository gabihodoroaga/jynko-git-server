import { Injectable, inject, signal } from '@angular/core';
import { Router } from '@angular/router';
import { Observable, catchError, finalize, of, tap, throwError } from 'rxjs';
import { UserMe } from '../models/api.models';
import { ApiService } from './api.service';
import { AuthStateService } from './auth-state.service';

export const IAP_CLEAR_COOKIE_PATH = '/?gcp-iap-mode=CLEAR_LOGIN_COOKIE';

@Injectable({
  providedIn: 'root'
})
export class AuthService {
  private readonly api = inject(ApiService);
  private readonly router = inject(Router);
  readonly state = inject(AuthStateService);

  readonly user = this.state.user;
  readonly loading = this.state.loading;
  readonly sessionExpired = this.state.sessionExpired;
  readonly devSignedOut = this.state.devSignedOut;
  readonly isDevAuthMode = this.state.isDevAuthMode;
  readonly recentDevUsers = this.state.recentDevUsers;
  readonly defaultDevEmail = this.state.defaultDevEmail;
  readonly activeDevOverride = this.state.activeDevOverride;

  readonly actionInProgress = signal<boolean>(false);

  /** Preset developer personas for 1-click multi-user RBAC & PR review testing in local dev mode. */
  readonly suggestedDevPersonas: readonly string[] = [
    'alice@example.com',
    'bob@example.com',
    'reviewer@example.com'
  ];

  /** GITS-32: saves the display name and updates the signed-in user in place. */
  updateDisplayName(name: string): Observable<{ email: string; name: string }> {
    return this.api.updateMyProfile(name).pipe(
      tap((res) => {
        const me = this.state.user();
        if (me && me.email === res.email) {
          this.state.user.set({ ...me, name: res.name });
        }
      })
    );
  }

  loadCurrentUser(): void {
    if (this.state.devSignedOut()) {
      this.state.loading.set(false);
      return;
    }
    this.state.loading.set(true);
    this.api.getMe().subscribe({
      next: (me) => {
        this.state.setAuthenticatedUser(me);
      },
      error: () => {
        this.state.loading.set(false);
      }
    });
  }

  isValidEmail(raw: string): boolean {
    const email = raw.trim().toLowerCase();
    if (email.length < 3 || email.length > 254) {
      return false;
    }
    if (/[\s\x00-\x1f\x7f]/.test(email)) {
      return false;
    }
    const at = email.indexOf('@');
    if (at <= 0 || at !== email.lastIndexOf('@') || at === email.length - 1) {
      return false;
    }
    const domain = email.slice(at + 1);
    return !domain.startsWith('.') && !domain.endsWith('.');
  }

  /**
   * Switches the active local development user (`X-Dev-User-Email` in `sessionStorage`),
   * verifies `/api/v1/me`, and reloads the active route so all views reflect the new user's permissions.
   * Passing `null` or `""` resets to the server's configured `DEV_USER_EMAIL`.
   */
  switchDevUser(rawEmail: string | null): Observable<UserMe> {
    const previousOverride = this.state.getDevEmailOverride();
    const wasSignedOut = this.state.devSignedOut();
    const trimmed = (rawEmail ?? '').trim().toLowerCase();

    if (trimmed && !this.isValidEmail(trimmed)) {
      return throwError(() => new Error('Enter a valid email address (for example, reviewer@company.com).'));
    }

    this.actionInProgress.set(true);
    this.state.clearDevSignedOut();
    this.state.setDevEmailOverride(trimmed || null);

    return this.api.getMe().pipe(
      tap((me) => {
        this.state.setAuthenticatedUser(me);
        void this.reloadCurrentRoute();
      }),
      catchError((err) => {
        this.state.setDevEmailOverride(previousOverride || null);
        if (wasSignedOut) {
          this.state.markDevSignedOut(this.state.recentDevUsers(), this.state.defaultDevEmail());
        }
        return throwError(() => err);
      }),
      finalize(() => {
        this.actionInProgress.set(false);
      })
    );
  }

  /**
   * Signs out of the current session:
   * - In Local Dev mode (`ALLOW_DEV_AUTH=true`), clears site caches and places the current tab in a signed-out state.
   * - Behind Google Cloud IAP / OIDC, purges site data (`Clear-Site-Data`) and navigates to `/?gcp-iap-mode=CLEAR_LOGIN_COOKIE`.
   */
  signOut(): void {
    if (this.isDevAuthMode()) {
      this.signOutDev();
      return;
    }
    this.performServerLogoutAndNavigate(IAP_CLEAR_COOKIE_PATH);
  }

  /**
   * Clears Jynko & IAP session cookies and directs the browser through Google's Account Chooser
   * so the user can select a different Google Workspace / Gmail identity even in single-account sessions.
   */
  switchGoogleAccount(): void {
    if (typeof window === 'undefined') {
      return;
    }
    const continueUrl = `${window.location.origin}${IAP_CLEAR_COOKIE_PATH}`;
    const chooserUrl = `https://accounts.google.com/AccountChooser?continue=${encodeURIComponent(continueUrl)}`;
    this.performServerLogoutAndNavigate(chooserUrl);
  }

  /**
   * Signs out of the upstream Google browser session (`https://accounts.google.com/Logout`) after clearing Jynko site data.
   */
  signOutGoogleCompletely(): void {
    this.performServerLogoutAndNavigate('https://accounts.google.com/Logout');
  }

  /**
   * Re-authenticates when an IAP session cookie has expired in the background.
   */
  reauthenticateSession(): void {
    if (typeof window === 'undefined') {
      return;
    }
    window.location.assign(IAP_CLEAR_COOKIE_PATH);
  }

  private signOutDev(): void {
    const preservedRecent = [...this.state.recentDevUsers()];
    const preservedDefault = this.state.defaultDevEmail();
    this.actionInProgress.set(true);

    this.api
      .logout()
      .pipe(
        catchError(() => of(null)),
        finalize(() => {
          void this.clearClientCaches().finally(() => {
            this.state.markDevSignedOut(preservedRecent, preservedDefault);
            this.actionInProgress.set(false);
            void this.router.navigateByUrl('/');
          });
        })
      )
      .subscribe();
  }

  private performServerLogoutAndNavigate(targetUrl: string): void {
    if (typeof window === 'undefined') {
      return;
    }
    this.actionInProgress.set(true);
    this.api
      .logout()
      .pipe(
        catchError(() => of(null)),
        finalize(() => {
          void this.clearClientCaches().finally(() => {
            window.location.assign(targetUrl);
          });
        })
      )
      .subscribe();
  }

  private async clearClientCaches(): Promise<void> {
    if (typeof window === 'undefined') {
      return;
    }
    try {
      if ('serviceWorker' in navigator && navigator.serviceWorker.controller) {
        await new Promise<void>((resolve) => {
          const channel = new MessageChannel();
          const timer = window.setTimeout(() => resolve(), 250);
          channel.port1.onmessage = () => {
            window.clearTimeout(timer);
            resolve();
          };
          navigator.serviceWorker.controller?.postMessage({ action: 'CLEAR_AUTH_CACHE' }, [channel.port2]);
        });
      }
    } catch {
      // Ignore SW postMessage errors
    }

    try {
      if ('caches' in window) {
        const keys = await window.caches.keys();
        await Promise.all(keys.map((key) => window.caches.delete(key)));
      }
    } catch {
      // Ignore CacheStorage errors
    }
  }

  private async reloadCurrentRoute(): Promise<void> {
    const currentUrl = this.router.url || '/';
    const bounceTarget = currentUrl.startsWith('/new') ? '/' : '/new';
    await this.router.navigateByUrl(bounceTarget, { skipLocationChange: true });
    await this.router.navigateByUrl(currentUrl);
  }
}
