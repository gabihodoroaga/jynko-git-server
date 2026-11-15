import { Injectable, computed, signal } from '@angular/core';
import { UserMe } from '../models/api.models';

const DEV_EMAIL_KEY = 'jynko.devUserEmail';
const DEV_SIGNED_OUT_KEY = 'jynko.devSignedOut';
const DEV_DEFAULT_EMAIL_KEY = 'jynko.devDefaultEmail';
const RECENT_DEV_USERS_KEY = 'jynko.recentDevUsers';
const MAX_RECENT_DEV_USERS = 6;

@Injectable({
  providedIn: 'root'
})
export class AuthStateService {
  readonly user = signal<UserMe | null>(null);
  readonly loading = signal<boolean>(true);
  readonly sessionExpired = signal<boolean>(false);
  readonly devSignedOut = signal<boolean>(this.readSessionFlag(DEV_SIGNED_OUT_KEY));
  readonly defaultDevEmail = signal<string>(this.readSessionString(DEV_DEFAULT_EMAIL_KEY) || 'dev@localhost');
  readonly recentDevUsers = signal<string[]>(this.readRecentUsers());

  readonly isDevAuthMode = computed<boolean>(() => {
    const u = this.user();
    if (u) {
      return Boolean(u.allowDevAuth || u.authMode === 'dev');
    }
    return this.devSignedOut();
  });

  readonly activeDevOverride = signal<string>(this.readSessionString(DEV_EMAIL_KEY));

  getDevEmailOverride(): string {
    return this.activeDevOverride();
  }

  setDevEmailOverride(email: string | null): void {
    const normalized = (email ?? '').trim().toLowerCase();
    this.activeDevOverride.set(normalized);
    if (typeof window === 'undefined') {
      return;
    }
    try {
      if (normalized) {
        window.sessionStorage.setItem(DEV_EMAIL_KEY, normalized);
      } else {
        window.sessionStorage.removeItem(DEV_EMAIL_KEY);
      }
    } catch {
      // Ignore storage quota / private-mode errors
    }
  }

  setAuthenticatedUser(me: UserMe): void {
    this.user.set(me);
    this.loading.set(false);
    this.sessionExpired.set(false);
    this.setDevSignedOutFlag(false);
    if (me.defaultDevEmail) {
      this.setDefaultDevEmail(me.defaultDevEmail);
    }
    if (me.allowDevAuth && me.email) {
      this.rememberDevUser(me.email);
      if (me.defaultDevEmail) {
        this.rememberDevUser(me.defaultDevEmail);
      }
    }
  }

  markSessionExpired(): void {
    if (!this.devSignedOut()) {
      this.sessionExpired.set(true);
    }
  }

  dismissSessionExpired(): void {
    this.sessionExpired.set(false);
  }

  markDevSignedOut(preservedRecent: string[], preservedDefaultEmail: string): void {
    this.user.set(null);
    this.loading.set(false);
    this.sessionExpired.set(false);
    this.setDevEmailOverride(null);
    this.setDefaultDevEmail(preservedDefaultEmail);
    this.writeRecentUsers(preservedRecent);
    this.setDevSignedOutFlag(true);
  }

  clearDevSignedOut(): void {
    this.setDevSignedOutFlag(false);
  }

  rememberDevUser(rawEmail: string): void {
    const email = rawEmail.trim().toLowerCase();
    if (!email || !email.includes('@')) {
      return;
    }
    const existing = this.recentDevUsers().filter((item) => item !== email);
    const updated = [email, ...existing].slice(0, MAX_RECENT_DEV_USERS);
    this.writeRecentUsers(updated);
  }

  private setDefaultDevEmail(email: string): void {
    const clean = email.trim().toLowerCase();
    if (!clean) {
      return;
    }
    this.defaultDevEmail.set(clean);
    if (typeof window !== 'undefined') {
      try {
        window.sessionStorage.setItem(DEV_DEFAULT_EMAIL_KEY, clean);
      } catch {
        // Ignore storage errors
      }
    }
  }

  private setDevSignedOutFlag(signedOut: boolean): void {
    this.devSignedOut.set(signedOut);
    if (typeof window === 'undefined') {
      return;
    }
    try {
      if (signedOut) {
        window.sessionStorage.setItem(DEV_SIGNED_OUT_KEY, '1');
      } else {
        window.sessionStorage.removeItem(DEV_SIGNED_OUT_KEY);
      }
    } catch {
      // Ignore storage errors
    }
  }

  private readSessionFlag(key: string): boolean {
    return this.readSessionString(key) === '1';
  }

  private readSessionString(key: string): string {
    if (typeof window === 'undefined') {
      return '';
    }
    try {
      return (window.sessionStorage.getItem(key) ?? '').trim();
    } catch {
      return '';
    }
  }

  private readRecentUsers(): string[] {
    if (typeof window === 'undefined') {
      return [];
    }
    try {
      const raw = window.localStorage.getItem(RECENT_DEV_USERS_KEY);
      if (!raw) {
        return [];
      }
      const parsed: unknown = JSON.parse(raw);
      if (!Array.isArray(parsed)) {
        return [];
      }
      return parsed
        .filter((v): v is string => typeof v === 'string' && v.includes('@'))
        .map((v) => v.trim().toLowerCase())
        .slice(0, MAX_RECENT_DEV_USERS);
    } catch {
      return [];
    }
  }

  private writeRecentUsers(users: string[]): void {
    const deduped = Array.from(new Set(users.map((u) => u.trim().toLowerCase()).filter((u) => u.includes('@')))).slice(
      0,
      MAX_RECENT_DEV_USERS
    );
    this.recentDevUsers.set(deduped);
    if (typeof window === 'undefined') {
      return;
    }
    try {
      window.localStorage.setItem(RECENT_DEV_USERS_KEY, JSON.stringify(deduped));
    } catch {
      // Ignore storage errors
    }
  }
}
