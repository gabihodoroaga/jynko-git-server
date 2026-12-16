import {
  Component,
  ElementRef,
  HostListener,
  OnInit,
  ViewChild,
  computed,
  inject,
  signal
} from '@angular/core';
import { NavigationEnd, Router, RouterLink, RouterLinkActive, RouterOutlet } from '@angular/router';
import { toSignal } from '@angular/core/rxjs-interop';
import { filter, map } from 'rxjs';
import { RepoContextService } from './core/services/repo-context.service';
import { Repository } from './core/models/api.models';
import { RepoBadgesComponent } from './features/repo/repo-badges.component';
import { isHomeRoute, parseRepoRoute, repoBreadcrumbTitle } from './shared/utils/app-breadcrumbs';
import { visibleRepoDescription } from './shared/utils/repo-header';
import { AuthService } from './core/services/auth.service';
import { PwaService } from './core/services/pwa.service';
import { PullToRefreshComponent } from './shared/components/pull-to-refresh.component';
import { YokoIconComponent } from './shared/ui/yoko-icon.component';
import { DisplayNameDialogComponent } from './shared/components/display-name-dialog.component';

@Component({
  selector: 'app-root',
  standalone: true,
  imports: [RouterOutlet, RouterLink, RouterLinkActive, PullToRefreshComponent, RepoBadgesComponent, YokoIconComponent, DisplayNameDialogComponent],
  template: `
    <!-- Pull-to-refresh gesture & indicator (installed PWA only) -->
    <app-pull-to-refresh></app-pull-to-refresh>

    <!-- Persistent polite live region for screen-reader version/status announcements -->
    <div class="sr-only" aria-live="polite" aria-atomic="true">
      {{ liveStatusMessage() }}
    </div>

    <!-- Session Expired Alert Banner (IAP / OIDC 401 Detection) -->
    @if (auth.sessionExpired()) {
      <div role="alert"
           class="bg-[#FFF5F5] border-b border-[#FAD1D1] px-3 py-2.5 text-xs text-[#C92A2A]">
        <div class="w-full flex flex-wrap items-center justify-between gap-2.5">
          <div class="flex items-center space-x-2 min-w-0">
            <app-yoko-icon name="warning" [size]="16" class="text-[#C92A2A]"></app-yoko-icon>
            <span class="font-medium">
              Your authentication session has expired or is no longer valid. Sign in again to continue.
            </span>
          </div>
          <div class="flex items-center space-x-2 shrink-0">
            @if (auth.isDevAuthMode()) {
              <button type="button"
                      (click)="openSwitchUserModal($event)"
                      class="e-btn e-btn-danger-solid min-h-7 px-3 py-1 text-xs">
                Choose Dev user
              </button>
            } @else {
              <button type="button"
                      (click)="auth.reauthenticateSession()"
                      class="e-btn e-btn-danger-solid min-h-7 px-3 py-1 text-xs">
                Sign in again
              </button>
              <button type="button"
                      (click)="auth.switchGoogleAccount()"
                      class="e-btn e-btn-outline min-h-7 px-3 py-1 text-xs">
                Switch account
              </button>
            }
            <button type="button"
                    (click)="auth.state.dismissSessionExpired()"
                    aria-label="Dismiss session expiration alert"
                    class="e-btn e-btn-ghost min-h-7 px-2 py-1 text-xs">
              Dismiss
            </button>
          </div>
        </div>
      </div>
    }

    <!-- Top Inline Update Notification Banner -->
    @if (pwa.updateAvailable()) {
      <div role="region" aria-label="Application update notification"
           class="bg-accent-wash border-b border-accent-line px-3 py-2 text-xs text-ink-1">
        <div class="w-full flex flex-wrap items-center justify-between gap-2.5">
          <div class="flex items-center space-x-2 min-w-0">
            <span class="inline-flex h-2 w-2 rounded-full bg-accent shrink-0" aria-hidden="true"></span>
            @if (pwa.serverUpdateAvailable() && pwa.latestVersion(); as latest) {
              <span class="font-medium">
                New version <strong class="font-semibold font-mono">v{{ latest.version }}</strong>
                @if (latest.commit && latest.commit !== 'dev') {
                  <span class="text-ink-2 font-mono">({{ latest.commit }})</span>
                }
                is available
                @if (pwa.currentVersion(); as cur) {
                  <span class="text-ink-3 hidden sm:inline">(running v{{ cur.version }})</span>
                }.
              </span>
            } @else {
              <span class="font-medium">An updated version of jynko Git Server is ready.</span>
            }
          </div>
          <div class="flex items-center space-x-2 shrink-0">
            <button type="button"
                    (click)="pwa.applyUpdate()"
                    [disabled]="pwa.reloading()"
                    class="e-btn e-btn-primary min-h-7 px-3 py-1 text-xs">
              {{ pwa.reloading() ? 'Reloading…' : 'Reload' }}
            </button>
            <button type="button"
                    (click)="pwa.dismissUpdate()"
                    aria-label="Dismiss update notification"
                    class="e-btn e-btn-ghost min-h-7 px-2.5 py-1 text-xs">
              Later
            </button>
          </div>
        </div>
      </div>
    }

    @if (pwa.isOffline()) {
      <div role="status"
           class="bg-[#FFF9DB] border-b border-[#F3DF99] px-4 py-1.5 text-xs text-[#8C5A00] flex items-center justify-center space-x-2">
        <app-yoko-icon name="warning" [size]="16" class="text-[#8C5A00]"></app-yoko-icon>
        <span class="font-medium text-center">You are offline. Cached shell and local assets are active.</span>
      </div>
    }

    <!-- Sticky Mobile & Desktop Responsive Header -->
    <header class="border-b border-line bg-surface-bar sticky top-0 z-30 pt-[env(safe-area-inset-top)]">
      <div class="w-full px-3 h-14 flex items-center justify-between gap-3">
        <!-- Logo, Title & Version Badge -->
        <div class="flex items-center space-x-2.5 sm:space-x-3.5 min-w-0">
          <a routerLink="/" (click)="mobileMenuOpen.set(false)"
             aria-label="jynko Git Server home" title="jynko Git Server"
             data-testid="app-home-icon"
             class="flex items-center text-ink-1 hover:text-accent-hover transition shrink-0">
            <span class="inline-flex items-center justify-center w-8 h-8 rounded-md bg-accent-wash border border-accent-line text-accent-hover shrink-0">
              <svg aria-hidden="true" width="18" height="18" viewBox="0 0 24 24" fill="none">
                <path d="M9 18.5C9 20.433 7.433 22 5.5 22C3.567 22 2 20.433 2 18.5C2 16.567 3.567 15 5.5 15C7.433 15 9 16.567 9 18.5ZM9 18.5H11.5C12.6046 18.5 13.5 17.6046 13.5 16.5V8C13.5 6.89543 14.3954 6 15.5 6H21M21 6L18 3M21 6L18 9" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"/>
              </svg>
            </span>
          </a>

          <!-- Breadcrumb navigation: "Repos" (GITS-24) on top-level pages, only owner/repo (+ badges) on repository pages (GITS-15) -->
          @if (!auth.devSignedOut()) {
            <nav aria-label="Breadcrumb" class="min-w-0" data-testid="app-breadcrumb">
              <ol class="flex items-center gap-1.5 sm:gap-2 text-sm min-w-0">
                @if (activeRepo(); as r) {
                  <!-- GITS-15: repository pages show only namespace/repo, without the home crumb -->
                  <li class="flex items-center gap-2 min-w-0">
                    <a [routerLink]="['/r', r.owner, r.repo]"
                       [attr.title]="activeRepoTitle()"
                       aria-current="page"
                       data-testid="breadcrumb-repo"
                       class="px-1.5 py-1 font-semibold tracking-[-0.025em] text-ink-1 hover:text-accent-hover transition truncate min-w-0"><span class="font-normal text-ink-3">{{ r.owner }}</span><span class="text-ink-3 font-normal px-0.5">/</span>{{ r.repo }}</a>
                    @if (activeRepoDetails(); as repo) {
                      <app-repo-badges [repository]="repo" [role]="repoCtx.role()"></app-repo-badges>
                    }
                  </li>
                } @else {
                  <li class="shrink-0">
                    <a routerLink="/"
                       aria-current="page"
                       data-testid="breadcrumb-home"
                       class="px-1.5 py-1 rounded-md transition text-ink-1 font-semibold tracking-[-0.025em]">
                      Repos
                    </a>
                  </li>
                }
              </ol>
            </nav>
          }
        </div>

        <!-- Right Side Header Controls -->
        <div class="flex items-center space-x-1.5 sm:space-x-2.5 text-xs shrink-0">
          <!-- Refresh Button (installed PWA only: no browser reload control is available there) -->
          @if (pwa.isStandalone()) {
            <button type="button"
                    (click)="refreshApp()"
                    [disabled]="pwa.reloading()"
                    [attr.aria-label]="pwa.reloading() ? 'Refreshing…' : 'Refresh page'"
                    title="Refresh (or pull down from the top of the page)"
                    class="e-btn e-btn-outline min-h-8 min-w-8 px-2">
              <app-yoko-icon name="repeat" [size]="16" [class.animate-spin]="pwa.reloading()"></app-yoko-icon>
            </button>
          }

          <!-- Install PWA Button (Desktop / Tablet) -->
          @if (pwa.canInstall()) {
            <button type="button"
                    (click)="installApp()"
                    class="hidden sm:inline-flex items-center space-x-1.5 min-h-8 px-3 py-1 rounded-md bg-accent-wash hover:bg-[#DFE7FF] text-accent-hover border border-accent-line font-medium transition cursor-pointer">
              <app-yoko-icon name="download" [size]="16"></app-yoko-icon>
              <span>Install app</span>
            </button>
          }

          <!-- User Account Menu (Desktop & Tablet) -->
          @if (user(); as me) {
            <button #accountTrigger
                    id="user-account-trigger"
                    type="button"
                    aria-haspopup="menu"
                    [attr.aria-expanded]="accountMenuOpen()"
                    [attr.commandfor]="'user-account-menu'"
                    [attr.command]="'toggle-popover'"
                    (pointerdown)="onMenuTriggerPointerDown($event)"
                    (click)="onMenuTriggerClick($event)"
                    (keydown)="onMenuTriggerKeydown($event)"
                    class="account-menu-trigger hidden md:inline-flex items-center space-x-2 min-h-8 px-2.5 py-1 rounded-md bg-surface-chip hover:bg-[#EAECEF] border border-line-soft text-ink-1 transition cursor-pointer">
              <span class="w-2 h-2 rounded-full shrink-0"
                    [class.bg-[#8C5A00]]="me.allowDevAuth"
                    [class.bg-accent]="!me.allowDevAuth"
                    aria-hidden="true"></span>
              <span class="font-medium truncate max-w-[140px] lg:max-w-[180px]">{{ me.email }}</span>
              @if (me.allowDevAuth) {
                <span class="e-pill e-pill-warn text-[11px]">Dev</span>
              }
              <app-yoko-icon name="chevronDown" [size]="14" class="text-ink-2"></app-yoko-icon>
            </button>
            <!-- Immediately after trigger so browsers add no implicit aria-details -->
            <div #accountMenuPopover
                 id="user-account-menu"
                 [attr.popover]="'auto'"
                 (toggle)="onAccountPopoverToggle($event)"
                 class="account-menu-popover w-72 rounded-lg border border-line bg-white p-1.5 text-ink-1 z-50">
              <div class="px-3 py-2 border-b border-line-soft mb-1">
                <div class="flex items-center justify-between gap-2">
                  <span class="text-xs font-medium text-ink-3">Signed in as</span>
                  <span class="e-pill text-[11px]"
                        [class.e-pill-warn]="me.allowDevAuth"
                        [class.e-pill-accent]="!me.allowDevAuth">
                    {{ authModeLabel(me.authMode, me.allowDevAuth) }}
                  </span>
                </div>
                @if (me.name) {
                  <p class="text-xs font-semibold text-ink-1 truncate mt-0.5" data-testid="account-display-name">{{ me.name }}</p>
                  <p class="text-[11px] text-ink-3 truncate">{{ me.email }}</p>
                } @else {
                  <p class="text-xs font-semibold text-ink-1 truncate mt-0.5">{{ me.email }}</p>
                }
              </div>

              <!-- Nested focusgroup inside popover so Chromium preserves focusgroup keyboard navigation -->
              <div #accountFocusGroup
                   [attr.focusgroup]="'menu nomemory'"
                   aria-labelledby="user-account-trigger"
                   (keydown)="onAccountMenuKeydown($event)"
                   (pointermove)="onAccountMenuPointerMove($event)"
                   class="account-menu-group flex flex-col">
                <!-- GITS-32: display name shown as "Name <email>" on PRs, reviews, comments and merges -->
                <button type="button"
                        (click)="openDisplayNameDialog($event)"
                        data-testid="account-display-name-button"
                        class="w-full min-h-9 px-3 py-2 rounded-md text-left text-xs font-medium text-ink-2 hover:text-ink-1 hover:bg-surface-sub flex items-center space-x-2.5 transition cursor-pointer">
                  <app-yoko-icon name="user" [size]="16" class="text-ink-2"></app-yoko-icon>
                  <span>{{ me.name ? 'Change display name…' : 'Set display name…' }}</span>
                </button>

                @if (me.allowDevAuth) {
                  <button type="button"
                          (click)="openSwitchUserModal($event)"
                          class="w-full min-h-9 px-3 py-2 rounded-md text-left text-xs font-medium text-ink-2 hover:text-ink-1 hover:bg-surface-sub flex items-center space-x-2.5 transition cursor-pointer">
                    <app-yoko-icon name="user" [size]="16" class="text-ink-2"></app-yoko-icon>
                    <span>Switch Dev user…</span>
                  </button>

                  @if (auth.activeDevOverride() && me.email !== auth.defaultDevEmail()) {
                    <button type="button"
                            (click)="resetToDefaultDevUser($event)"
                            class="w-full min-h-9 px-3 py-2 rounded-md text-left text-xs font-medium text-ink-2 hover:text-ink-1 hover:bg-surface-sub flex items-center space-x-2.5 transition cursor-pointer">
                      <app-yoko-icon name="repeat" [size]="16" class="text-ink-2"></app-yoko-icon>
                      <span class="truncate">Reset to {{ auth.defaultDevEmail() }}</span>
                    </button>
                  }

                  <hr class="my-1 border-line-soft">

                  <button type="button"
                          (click)="handleSignOut($event)"
                          [disabled]="auth.actionInProgress()"
                          class="w-full min-h-9 px-3 py-2 rounded-md text-left text-xs font-medium text-[#C92A2A] hover:bg-[#FFF5F5] disabled:opacity-60 flex items-center space-x-2.5 transition cursor-pointer">
                    <app-yoko-icon name="arrowRight" [size]="16" class="text-[#C92A2A]"></app-yoko-icon>
                    <span>Sign out</span>
                  </button>
                } @else {
                  <button type="button"
                          (click)="handleSwitchGoogleAccount($event)"
                          [disabled]="auth.actionInProgress()"
                          class="w-full min-h-9 px-3 py-2 rounded-md text-left text-xs font-medium text-ink-2 hover:text-ink-1 hover:bg-surface-sub disabled:opacity-60 flex items-center space-x-2.5 transition cursor-pointer">
                    <app-yoko-icon name="repeat" [size]="16" class="text-ink-2"></app-yoko-icon>
                    <span>Switch Google account</span>
                  </button>

                  <hr class="my-1 border-line-soft">

                  <button type="button"
                          (click)="handleSignOut($event)"
                          [disabled]="auth.actionInProgress()"
                          class="w-full min-h-9 px-3 py-2 rounded-md text-left text-xs font-medium text-[#C92A2A] hover:bg-[#FFF5F5] disabled:opacity-60 flex items-center space-x-2.5 transition cursor-pointer">
                    <app-yoko-icon name="arrowRight" [size]="16" class="text-[#C92A2A]"></app-yoko-icon>
                    <span>Sign out (clear IAP session)</span>
                  </button>

                  <button type="button"
                          (click)="handleSignOutGoogleCompletely($event)"
                          [disabled]="auth.actionInProgress()"
                          class="w-full min-h-9 px-3 py-2 rounded-md text-left text-xs font-medium text-ink-2 hover:text-ink-1 hover:bg-surface-sub disabled:opacity-60 flex items-center space-x-2.5 transition cursor-pointer">
                    <app-yoko-icon name="externalLink" [size]="16" class="text-ink-2"></app-yoko-icon>
                    <span>Sign out of Google browser</span>
                  </button>
                }
              </div>
            </div>
          } @else if (auth.devSignedOut()) {
            <button type="button"
                    (click)="openSwitchUserModal($event)"
                    class="hidden md:inline-flex e-btn e-btn-primary min-h-8 px-3 py-1 text-xs">
              <span>Sign in (Dev)</span>
            </button>
          }

          <!-- App & Version Details Modal Button -->
          <button type="button"
                  (click)="openPwaModal()"
                  aria-label="Application and version details"
                  class="min-h-8 min-w-8 px-2 py-1 rounded-md text-ink-2 hover:text-ink-1 hover:bg-surface-sub bg-white border border-line transition cursor-pointer relative inline-flex items-center justify-center">
            @if (pwa.isStandalone()) {
              <span class="inline-flex items-center space-x-1 text-[11px] font-medium text-[#2B8A3E] px-0.5">
                <span class="w-1.5 h-1.5 rounded-full bg-[#2B8A3E]" aria-hidden="true"></span>
                <span class="hidden sm:inline">PWA</span>
              </span>
            } @else {
              <app-yoko-icon name="desktop" [size]="16"></app-yoko-icon>
            }
            @if (pwa.hasPendingUpdate()) {
              <span class="absolute -top-1 -right-1 w-2.5 h-2.5 rounded-full bg-accent ring-2 ring-white" aria-hidden="true"></span>
            }
          </button>

          <!-- Mobile Hamburger Toggle Button -->
          <button type="button"
                  (click)="mobileMenuOpen.set(!mobileMenuOpen())"
                  [attr.aria-expanded]="mobileMenuOpen()"
                  aria-label="Toggle navigation menu"
                  class="md:hidden min-h-8 min-w-8 p-1.5 rounded-md text-ink-2 hover:text-ink-1 hover:bg-surface-sub bg-white border border-line transition cursor-pointer inline-flex items-center justify-center">
            @if (mobileMenuOpen()) {
              <app-yoko-icon name="cross" [size]="16"></app-yoko-icon>
            } @else {
              <app-yoko-icon name="list" [size]="16"></app-yoko-icon>
            }
          </button>
        </div>
      </div>

      <!-- Mobile Dropdown Navigation Menu -->
      @if (mobileMenuOpen()) {
        <div class="md:hidden border-t border-line bg-white px-4 py-3 space-y-2.5">
          @if (!auth.devSignedOut()) {
            <nav aria-label="Mobile" class="space-y-1">
              <a routerLink="/" [routerLinkActiveOptions]="{ exact: true }" routerLinkActive="bg-accent-wash text-accent-hover font-semibold"
                 (click)="mobileMenuOpen.set(false)"
                 class="flex items-center space-x-2.5 px-3 py-2.5 rounded-md text-ink-2 hover:bg-surface-sub transition text-sm">
                <app-yoko-icon name="folder" [size]="16" class="text-ink-2"></app-yoko-icon>
                <span>Repos</span>
              </a>
              <a routerLink="/csr/import" routerLinkActive="bg-accent-wash text-accent-hover font-semibold"
                 (click)="mobileMenuOpen.set(false)"
                 class="flex items-center justify-between px-3 py-2.5 rounded-md text-ink-2 hover:bg-surface-sub transition text-sm">
                <div class="flex items-center space-x-2.5">
                  <app-yoko-icon name="cloudAccept" [size]="16" class="text-ink-2"></app-yoko-icon>
                  <span>CSR Migration Hub</span>
                </div>
                <span class="e-pill e-pill-warn text-[11px]">Mirror</span>
              </a>
            </nav>
          }

          @if (pwa.canInstall()) {
            <div class="pt-2 border-t border-line-soft">
              <button type="button"
                      (click)="installApp()"
                      class="w-full min-h-10 py-2.5 px-3 rounded-md bg-accent-wash hover:bg-[#DFE7FF] text-accent-hover border border-accent-line text-xs font-semibold flex items-center justify-center space-x-1.5 transition cursor-pointer">
                <app-yoko-icon name="download" [size]="16"></app-yoko-icon>
                <span>Install jynko application</span>
              </button>
            </div>
          }

          @if (user(); as me) {
            <div class="pt-2.5 border-t border-line-soft space-y-2">
              <div class="flex items-center justify-between text-xs text-ink-2 px-3 py-1">
                <span class="inline-flex items-center space-x-1.5">
                  <span>Signed in</span>
                  <span class="e-pill text-[11px]"
                        [class.e-pill-warn]="me.allowDevAuth"
                        [class.e-pill-accent]="!me.allowDevAuth">
                    {{ authModeLabel(me.authMode, me.allowDevAuth) }}
                  </span>
                </span>
                <span class="font-semibold text-ink-1 truncate max-w-[180px]">{{ me.email }}</span>
              </div>

              <div class="grid grid-cols-2 gap-2 px-1">
                <button type="button"
                        (click)="openDisplayNameDialog($event)"
                        class="col-span-2 e-btn e-btn-outline text-xs">
                  {{ me.name ? 'Change display name…' : 'Set display name…' }}
                </button>
                @if (me.allowDevAuth) {
                  <button type="button"
                          (click)="openSwitchUserModal($event)"
                          class="e-btn e-btn-outline text-xs">
                    Switch user…
                  </button>
                } @else {
                  <button type="button"
                          (click)="handleSwitchGoogleAccount($event)"
                          [disabled]="auth.actionInProgress()"
                          class="e-btn e-btn-outline text-xs">
                    Switch account
                  </button>
                }

                <button type="button"
                        (click)="handleSignOut($event)"
                        [disabled]="auth.actionInProgress()"
                        class="e-btn e-btn-danger text-xs">
                  Sign out
                </button>
              </div>
            </div>
          } @else if (auth.devSignedOut()) {
            <div class="pt-2 border-t border-line-soft">
              <button type="button"
                      (click)="openSwitchUserModal($event)"
                      class="w-full e-btn e-btn-primary text-xs">
                Sign in (local Dev)
              </button>
            </div>
          }
        </div>
      }
    </header>

    <!-- GITS-14: repository pages render edge-to-edge so top bar, tabs, toolbar and panes stack without gaps -->
    <main class="flex-1 w-full min-w-0"
          data-testid="app-main"
          [class]="activeRepo() || isHome() ? 'pb-[env(safe-area-inset-bottom)]' : 'px-3 py-4 sm:py-6 pb-[calc(1.5rem+env(safe-area-inset-bottom))]'">
      @if (auth.devSignedOut()) {
        <div class="max-w-md mx-auto my-10 bg-white rounded-lg border border-line p-6 sm:p-8 text-center space-y-5">
          <div class="w-12 h-12 mx-auto rounded-md bg-[#FFF9DB] border border-[#F3DF99] flex items-center justify-center text-[#8C5A00]">
            <app-yoko-icon name="user" [size]="20"></app-yoko-icon>
          </div>
          <div class="space-y-1.5">
            <h1 class="text-lg font-semibold text-ink-1">Signed out of local Dev session</h1>
            <p class="text-xs text-ink-2 leading-relaxed">
              This browser tab is signed out. Sign back in with the default local account or choose another developer identity to test repository permissions and pull requests.
            </p>
          </div>

          <div class="space-y-2.5">
            <button type="button"
                    (click)="quickSignInDev(null)"
                    [disabled]="auth.actionInProgress()"
                    class="w-full e-btn e-btn-primary text-xs">
              Sign in as {{ auth.defaultDevEmail() }} (default)
            </button>

            <button type="button"
                    (click)="openSwitchUserModal($event)"
                    [disabled]="auth.actionInProgress()"
                    class="w-full e-btn e-btn-outline text-xs">
              Sign in as another user…
            </button>
          </div>
        </div>
      } @else {
        <router-outlet></router-outlet>
      }
    </main>

    <!-- GITS-32: display name ("Name <email>") editor -->
    <app-display-name-dialog #displayNameDialog></app-display-name-dialog>

    <!-- Native Modal Dialog for Local Dev User Switching -->
    <dialog #switchUserDialog
            aria-labelledby="switch-user-dialog-title"
            (close)="onSwitchUserDialogClosed()"
            (click)="onSwitchDialogBackdropClick($event)"
            class="m-auto rounded-lg border border-line max-w-md w-[calc(100%-2rem)] p-0 bg-white text-ink-1 overflow-hidden">
      <div class="px-5 py-3.5 bg-surface-sub border-b border-line-soft flex items-center justify-between gap-3">
        <div class="flex items-center space-x-2.5">
          <div class="w-8 h-8 rounded-md bg-[#FFF9DB] border border-[#F3DF99] flex items-center justify-center text-[#8C5A00] shrink-0">
            <app-yoko-icon name="user" [size]="16"></app-yoko-icon>
          </div>
          <div>
            <h2 id="switch-user-dialog-title" class="text-sm font-semibold text-ink-1">
              {{ auth.devSignedOut() ? 'Sign in (local Dev mode)' : 'Switch local Dev user' }}
            </h2>
            <p class="text-xs text-ink-3">Tab-isolated identity via <span class="font-mono">X-Dev-User-Email</span></p>
          </div>
        </div>
        <button type="button"
                (click)="closeSwitchUserModal()"
                aria-label="Close switch user dialog"
                class="min-h-8 min-w-8 text-ink-3 hover:text-ink-1 p-1 rounded-md hover:bg-surface-chip transition cursor-pointer inline-flex items-center justify-center">
          <app-yoko-icon name="cross" [size]="16"></app-yoko-icon>
        </button>
      </div>

      <div class="p-5">
        @if (quickPickDevEmails().length > 0) {
          <div class="mb-4">
            <p class="text-xs font-medium text-ink-2 mb-2">Quick switch</p>
            <div class="flex flex-wrap gap-1.5">
              @for (candidate of quickPickDevEmails(); track candidate) {
                <button type="button"
                        (click)="selectQuickDevUser(candidate)"
                        [disabled]="auth.actionInProgress()"
                        class="dev-switch-control min-h-8 px-2.5 py-1 rounded-md border text-xs font-medium transition cursor-pointer inline-flex items-center space-x-1.5"
                        [class.bg-accent-wash]="user()?.email === candidate"
                        [class.border-accent-line]="user()?.email === candidate"
                        [class.text-accent-hover]="user()?.email === candidate"
                        [class.bg-surface-sub]="user()?.email !== candidate"
                        [class.border-line]="user()?.email !== candidate"
                        [class.text-ink-2]="user()?.email !== candidate"
                        [class.hover:bg-surface-chip]="user()?.email !== candidate">
                  <span class="truncate max-w-[200px]">{{ candidate }}</span>
                  @if (user()?.email === candidate) {
                    <span class="text-[11px] font-semibold text-accent-hover">(active)</span>
                  }
                </button>
              }
            </div>
          </div>
        }

        <form (submit)="submitSwitchDevUser($event)" novalidate class="space-y-4">
          <div class="space-y-1">
            <label for="dev-switch-email" class="block text-xs font-semibold text-ink-1">
              User email address <span aria-hidden="true" class="text-[#C92A2A]">*</span>
            </label>
            <p id="dev-switch-email-hint" class="text-[11px] text-ink-3">
              Applies only to this browser tab so you can test authors, collaborators, and reviewers side-by-side.
            </p>
            <input #devEmailInput
                   id="dev-switch-email"
                   name="email"
                   type="email"
                   required
                   autocomplete="email"
                   autocorrect="off"
                   autocapitalize="none"
                   spellcheck="false"
                   enterkeyhint="done"
                   placeholder="reviewer@company.com"
                   [value]="devEmailDraft()"
                   (input)="onDevEmailInput($event)"
                   (blur)="onDevEmailBlur()"
                   [attr.aria-invalid]="devEmailError() ? 'true' : null"
                   [attr.aria-describedby]="devEmailError() ? 'dev-switch-email-hint dev-switch-email-error' : 'dev-switch-email-hint'"
                   class="dev-switch-control e-input"
                   [class.border-[#C92A2A]]="Boolean(devEmailError())">
            @if (devEmailError(); as err) {
              <p id="dev-switch-email-error" role="alert" class="text-xs font-medium text-[#C92A2A] pt-0.5">
                {{ err }}
              </p>
            }
          </div>

          <div class="flex items-center justify-between gap-2 pt-1">
            <button type="button"
                    (click)="quickSignInDev(null)"
                    [disabled]="auth.actionInProgress()"
                    class="dev-switch-control e-btn e-btn-ghost text-xs">
              Use default ({{ auth.defaultDevEmail() }})
            </button>

            <div class="flex items-center space-x-2">
              <button type="button"
                      (click)="closeSwitchUserModal()"
                      class="dev-switch-control e-btn e-btn-outline text-xs">
                Cancel
              </button>
              <button type="submit"
                      [disabled]="auth.actionInProgress()"
                      class="dev-switch-control e-btn e-btn-primary text-xs">
                {{ auth.actionInProgress() ? 'Switching…' : 'Switch user' }}
              </button>
            </div>
          </div>
        </form>
      </div>
    </dialog>

    <!-- Native Modal Dialog for Application & Version Details -->
    <dialog #pwaDialog
            aria-labelledby="pwa-dialog-title"
            (close)="onPwaDialogClosed()"
            (click)="onDialogBackdropClick($event)"
            class="m-auto rounded-lg border border-line max-w-md w-[calc(100%-2rem)] p-0 bg-white text-ink-1 overflow-hidden">
      <div class="px-5 py-3.5 bg-surface-sub border-b border-line-soft flex items-center justify-between gap-3">
        <div class="flex items-center space-x-2.5">
          <div class="w-8 h-8 rounded-md bg-accent-wash border border-accent-line flex items-center justify-center text-accent-hover shrink-0">
            <app-yoko-icon name="desktop" [size]="16"></app-yoko-icon>
          </div>
          <div>
            <h2 id="pwa-dialog-title" class="text-sm font-semibold text-ink-1">Application &amp; version</h2>
            <p class="text-xs text-ink-3">jynko Git Server runtime &amp; PWA status</p>
          </div>
        </div>
        <button type="button"
                (click)="closePwaModal()"
                aria-label="Close dialog"
                class="min-h-8 min-w-8 text-ink-3 hover:text-ink-1 p-1 rounded-md hover:bg-surface-chip transition cursor-pointer inline-flex items-center justify-center">
          <app-yoko-icon name="cross" [size]="16"></app-yoko-icon>
        </button>
      </div>

      <div class="p-5">
        @if (pwa.hasPendingUpdate()) {
          <div class="mb-4 p-3 rounded-md bg-accent-wash border border-accent-line text-xs text-ink-1 space-y-2">
            <div class="flex items-center justify-between gap-2">
              <span class="font-semibold text-accent-hover">
                @if (pwa.serverUpdateAvailable() && pwa.latestVersion(); as latest) {
                  Update available: <span class="font-mono">v{{ latest.version }}</span>
                  @if (latest.commit && latest.commit !== 'dev') {
                    <span class="font-mono text-ink-2">({{ latest.commit }})</span>
                  }
                } @else {
                  A new application build is ready
                }
              </span>
            </div>
            <button type="button"
                    (click)="pwa.applyUpdate()"
                    [disabled]="pwa.reloading()"
                    class="w-full e-btn e-btn-primary text-xs">
              {{ pwa.reloading() ? 'Reloading…' : 'Reload & update now' }}
            </button>
          </div>
        }

        <div class="space-y-2 text-xs mb-5">
          <div class="flex items-center justify-between p-2.5 rounded-md bg-surface-sub border border-line-soft">
            <span class="text-ink-2 font-medium">Current version</span>
            @if (pwa.currentVersion(); as ver) {
              <span class="font-mono font-semibold text-ink-1">
                v{{ ver.version }}
                <span class="text-ink-3 font-normal">({{ ver.commit }})</span>
              </span>
            } @else {
              <span class="text-ink-3">Loading…</span>
            }
          </div>

          <div class="flex items-center justify-between p-2.5 rounded-md bg-surface-sub border border-line-soft">
            <span class="text-ink-2 font-medium">Update status</span>
            <div class="flex items-center space-x-2">
              @if (pwa.hasPendingUpdate()) {
                <span class="font-semibold text-accent-hover">Update ready</span>
              } @else {
                <span class="font-semibold text-[#2B8A3E]">Up to date</span>
              }
              <button type="button"
                      (click)="pwa.checkForUpdates(true)"
                      [disabled]="pwa.checkingUpdate() || pwa.isOffline()"
                      class="e-btn-row text-[11px]">
                {{ pwa.checkingUpdate() ? 'Checking…' : 'Check now' }}
              </button>
            </div>
          </div>

          <div class="flex items-center justify-between p-2.5 rounded-md bg-surface-sub border border-line-soft">
            <span class="text-ink-2 font-medium">Display mode</span>
            <span class="font-semibold text-ink-1">
              {{ pwa.isStandalone() ? 'Standalone app' : 'Browser window' }}
            </span>
          </div>

          <div class="flex items-center justify-between p-2.5 rounded-md bg-surface-sub border border-line-soft">
            <span class="text-ink-2 font-medium">Network status</span>
            <span class="inline-flex items-center space-x-1 font-semibold"
                  [class.text-[#2B8A3E]]="pwa.isOnline()"
                  [class.text-[#8C5A00]]="pwa.isOffline()">
              <span class="w-1.5 h-1.5 rounded-full"
                    aria-hidden="true"
                    [class.bg-[#2B8A3E]]="pwa.isOnline()"
                    [class.bg-[#8C5A00]]="pwa.isOffline()"></span>
              <span>{{ pwa.isOnline() ? 'Connected' : 'Offline' }}</span>
            </span>
          </div>

          <div class="flex items-center justify-between p-2.5 rounded-md bg-surface-sub border border-line-soft">
            <span class="text-ink-2 font-medium">Service worker</span>
            <div class="flex items-center space-x-2">
              <span class="font-semibold"
                    [class.text-[#2B8A3E]]="pwa.swEnabled()"
                    [class.text-ink-2]="!pwa.swEnabled()">
                {{ pwa.swEnabled() ? 'Active' : 'Disabled' }}
              </span>
              @if (pwa.swEnabled()) {
                <button type="button"
                        (click)="pwa.disableServiceWorker()"
                        class="e-btn-row text-[11px]">
                  Disable
                </button>
              } @else {
                <button type="button"
                        (click)="pwa.enableServiceWorker()"
                        class="e-btn-row text-[11px]">
                  Enable
                </button>
              }
            </div>
          </div>
        </div>

        @if (pwa.canInstall()) {
          <div class="mb-4 p-3 rounded-md bg-accent-wash border border-accent-line text-xs text-ink-1">
            <p class="font-medium mb-2">Install jynko directly to your device for instant launch and standalone window experience:</p>
            <button type="button"
                    (click)="installApp()"
                    class="w-full e-btn e-btn-primary text-xs">
              <app-yoko-icon name="download" [size]="16"></app-yoko-icon>
              <span>Install application</span>
            </button>
          </div>
        } @else if (!pwa.isStandalone()) {
          <div class="mb-4 p-3 rounded-md bg-surface-sub border border-line-soft text-xs text-ink-2 space-y-1">
            <p class="font-medium text-ink-1">To install on macOS / iOS / Chrome:</p>
            <ul class="list-disc list-inside space-y-0.5 text-ink-2">
              <li><strong class="text-ink-1">Chrome/Edge:</strong> Click install in the URL address bar.</li>
              <li><strong class="text-ink-1">Safari macOS:</strong> File &rarr; Add to Dock...</li>
              <li><strong class="text-ink-1">iOS Safari:</strong> Tap Share &rarr; Add to Home Screen.</li>
            </ul>
          </div>
        }

        <div class="flex justify-end">
          <button type="button"
                  (click)="closePwaModal()"
                  class="e-btn e-btn-outline text-xs">
            Close
          </button>
        </div>
      </div>
    </dialog>
  `
})
export class AppComponent implements OnInit {
  readonly auth = inject(AuthService);
  readonly pwa = inject(PwaService);
  readonly repoCtx = inject(RepoContextService);
  private readonly router = inject(Router);

  protected readonly Boolean = Boolean;

  /** Current router URL (after redirects). */
  private readonly currentUrl = toSignal(
    this.router.events.pipe(
      filter((e): e is NavigationEnd => e instanceof NavigationEnd),
      map((e) => e.urlAfterRedirects)
    ),
    { initialValue: this.router.url }
  );
  /** GITS-14: repository shown in the top bar breadcrumb (null outside `/r/:owner/:repo`). */
  readonly activeRepo = computed(() => parseRepoRoute(this.currentUrl()));
  /** Loaded details of the active repository (badges), only once they match the URL. */
  readonly activeRepoDetails = computed<Repository | null>(() => {
    const r = this.activeRepo();
    const repo = this.repoCtx.repository();
    return r && repo && repo.owner === r.owner && repo.name === r.repo ? repo : null;
  });
  readonly activeRepoDescription = computed<string>(() => visibleRepoDescription(this.activeRepoDetails()));
  /** GITS-15: tooltip for the repo breadcrumb (`owner/repo` + description). */
  readonly activeRepoTitle = computed<string>(() => repoBreadcrumbTitle(this.activeRepo(), this.activeRepoDescription()));
  /** GITS-15: the home page (repository table) renders edge-to-edge, without page padding. */
  readonly isHome = computed<boolean>(() => isHomeRoute(this.currentUrl()));

  @ViewChild('pwaDialog') private pwaDialogRef?: ElementRef<HTMLDialogElement>;
  @ViewChild('switchUserDialog') private switchUserDialogRef?: ElementRef<HTMLDialogElement>;
  @ViewChild('displayNameDialog') private displayNameDialog?: DisplayNameDialogComponent;
  @ViewChild('devEmailInput') private devEmailInputRef?: ElementRef<HTMLInputElement>;
  @ViewChild('accountTrigger') private accountTriggerRef?: ElementRef<HTMLButtonElement>;
  @ViewChild('accountMenuPopover') private accountMenuPopoverRef?: ElementRef<HTMLElement>;
  @ViewChild('accountFocusGroup') private accountFocusGroupRef?: ElementRef<HTMLElement>;

  readonly user = this.auth.user;
  readonly mobileMenuOpen = signal<boolean>(false);
  readonly accountMenuOpen = signal<boolean>(false);
  readonly devEmailDraft = signal<string>('');
  readonly devEmailEdited = signal<boolean>(false);
  readonly devEmailError = signal<string>('');
  private readonly authAnnouncement = signal<string>('');

  readonly liveStatusMessage = computed<string>(() => {
    return this.authAnnouncement() || this.pwa.liveAnnouncement();
  });

  readonly quickPickDevEmails = computed<string[]>(() => {
    const merged = [
      this.auth.defaultDevEmail(),
      ...this.auth.recentDevUsers(),
      ...this.auth.suggestedDevPersonas
    ];
    return Array.from(new Set(merged.map((e) => e.trim().toLowerCase()).filter((e) => e.includes('@')))).slice(0, 6);
  });

  private pointerPressedTrigger = false;
  private enterMenuOnOpen = false;

  ngOnInit(): void {
    this.auth.loadCurrentUser();
  }

  refreshApp(): void {
    this.mobileMenuOpen.set(false);
    void this.pwa.refreshApp();
  }

  authModeLabel(authMode?: string, allowDevAuth?: boolean): string {
    if (allowDevAuth || authMode === 'dev') {
      return 'Local Dev';
    }
    if (authMode === 'oidc') {
      return 'Google OIDC';
    }
    return 'Cloud IAP';
  }

  // --- Account Popover Menu Interaction (modern-web-guidance `menu` pattern + fallbacks) ---

  onMenuTriggerPointerDown(event: PointerEvent): void {
    event.preventDefault();
    this.pointerPressedTrigger = true;
  }

  onMenuTriggerClick(event: MouseEvent): void {
    const fromPointer = this.pointerPressedTrigger || event.detail > 0;
    this.pointerPressedTrigger = false;

    if (this.supportsInvokerCommands()) {
      this.enterMenuOnOpen = !fromPointer;
      return;
    }

    event.preventDefault();
    const popover = this.accountMenuPopoverRef?.nativeElement;
    const trigger = this.accountTriggerRef?.nativeElement;
    if (!popover || !trigger) {
      return;
    }
    if (this.isPopoverOpen(popover)) {
      this.closeAccountMenu({ fromPointer });
    } else {
      this.enterMenuOnOpen = !fromPointer;
      this.openPopoverWithSource(popover, trigger);
    }
  }

  onMenuTriggerKeydown(event: KeyboardEvent): void {
    if (event.key !== 'ArrowDown') {
      return;
    }
    event.preventDefault();
    const popover = this.accountMenuPopoverRef?.nativeElement;
    const trigger = this.accountTriggerRef?.nativeElement;
    if (!popover || !trigger) {
      return;
    }
    if (this.isPopoverOpen(popover)) {
      this.focusFirstMenuItem();
    } else {
      this.enterMenuOnOpen = true;
      trigger.click();
    }
  }

  onAccountPopoverToggle(event: Event): void {
    const popover = this.accountMenuPopoverRef?.nativeElement;
    const trigger = this.accountTriggerRef?.nativeElement;
    if (!popover) {
      return;
    }
    const toggleState = (event as { newState?: string }).newState;
    const isOpen = toggleState ? toggleState === 'open' : this.isPopoverOpen(popover);
    this.accountMenuOpen.set(isOpen);
    this.applyFocusgroupFallbackRoles();

    if (!isOpen) {
      this.enterMenuOnOpen = false;
      return;
    }

    if (trigger && !this.supportsAnchorPositioning()) {
      this.positionMenuFallback(popover, trigger);
    }

    if (this.enterMenuOnOpen) {
      this.enterMenuOnOpen = false;
      this.focusFirstMenuItem();
    } else if (trigger) {
      this.focusElement(trigger, false);
    }
  }

  onAccountMenuKeydown(event: KeyboardEvent): void {
    if (event.key === 'Escape') {
      event.preventDefault();
      event.stopPropagation();
      this.closeAccountMenu({ fromPointer: false });
      return;
    }

    if (event.key === 'Tab') {
      this.hidePopoverElement(this.accountMenuPopoverRef?.nativeElement);
      return;
    }

    const items = this.getEnabledMenuItems();
    if (items.length === 0) {
      return;
    }

    const current = items.indexOf(document.activeElement as HTMLButtonElement);
    if (event.key === 'Home' || event.key === 'End') {
      event.preventDefault();
      const target = event.key === 'Home' ? items[0] : items[items.length - 1];
      target.focus({ preventScroll: true });
      return;
    }

    if (!this.supportsNativeFocusgroup() && (event.key === 'ArrowDown' || event.key === 'ArrowUp')) {
      event.preventDefault();
      event.stopImmediatePropagation();
      const nextIndex =
        current < 0
          ? 0
          : (current + (event.key === 'ArrowUp' ? -1 : 1) + items.length) % items.length;
      items[nextIndex].focus({ preventScroll: true });
    }
  }

  onAccountMenuPointerMove(event: PointerEvent): void {
    const group = this.accountFocusGroupRef?.nativeElement;
    if (!group) {
      return;
    }
    const button = (event.target as HTMLElement | null)?.closest('button');
    if (button && group.contains(button) && !button.disabled) {
      this.focusElement(button, false);
    }
  }

  @HostListener('document:pointerdown', ['$event'])
  onDocumentPointerDown(event: PointerEvent): void {
    if (!this.accountMenuOpen() || this.supportsNativePopover()) {
      return;
    }
    const target = event.target as Node | null;
    if (!target) {
      return;
    }
    const trigger = this.accountTriggerRef?.nativeElement;
    const popover = this.accountMenuPopoverRef?.nativeElement;
    if (trigger?.contains(target) || popover?.contains(target)) {
      return;
    }
    this.hidePopoverElement(popover);
  }

  @HostListener('document:focusin', ['$event'])
  onDocumentFocusIn(event: FocusEvent): void {
    if (!this.accountMenuOpen()) {
      return;
    }
    const target = event.target as Node | null;
    if (!target) {
      return;
    }
    const trigger = this.accountTriggerRef?.nativeElement;
    const popover = this.accountMenuPopoverRef?.nativeElement;
    if (trigger?.contains(target) || popover?.contains(target)) {
      return;
    }
    this.hidePopoverElement(popover);
  }

  // --- Sign-Out & Account Switching Handlers ---

  handleSwitchGoogleAccount(event: MouseEvent): void {
    this.closeAccountMenu({ fromPointer: event.detail > 0 });
    this.mobileMenuOpen.set(false);
    this.announce('Redirecting to Google Account Chooser…');
    this.auth.switchGoogleAccount();
  }

  handleSignOut(event: MouseEvent): void {
    this.closeAccountMenu({ fromPointer: event.detail > 0 });
    this.mobileMenuOpen.set(false);
    this.announce('Signing out…');
    this.auth.signOut();
  }

  handleSignOutGoogleCompletely(event: MouseEvent): void {
    this.closeAccountMenu({ fromPointer: event.detail > 0 });
    this.mobileMenuOpen.set(false);
    this.announce('Signing out of Google session…');
    this.auth.signOutGoogleCompletely();
  }

  resetToDefaultDevUser(event: MouseEvent): void {
    this.closeAccountMenu({ fromPointer: event.detail > 0 });
    this.mobileMenuOpen.set(false);
    this.quickSignInDev(null);
  }

  /** GITS-32: opens the display name editor from the account menu (desktop) or the mobile menu. */
  openDisplayNameDialog(event?: Event): void {
    const fromPointer = event instanceof MouseEvent ? event.detail > 0 : false;
    this.closeAccountMenu({ fromPointer, restoreFocus: false });
    this.mobileMenuOpen.set(false);
    this.displayNameDialog?.open();
  }

  openSwitchUserModal(event?: Event): void {
    const fromPointer = event instanceof MouseEvent ? event.detail > 0 : false;
    this.closeAccountMenu({ fromPointer, restoreFocus: false });
    this.mobileMenuOpen.set(false);

    this.devEmailDraft.set(this.user()?.email ?? '');
    this.devEmailEdited.set(false);
    this.devEmailError.set('');

    const dlg = this.switchUserDialogRef?.nativeElement;
    if (dlg && !dlg.open) {
      dlg.showModal();
      setTimeout(() => {
        this.devEmailInputRef?.nativeElement.focus();
      }, 0);
    }
  }

  closeSwitchUserModal(): void {
    const dlg = this.switchUserDialogRef?.nativeElement;
    if (dlg?.open) {
      dlg.close();
    }
  }

  onSwitchUserDialogClosed(): void {
    this.devEmailError.set('');
  }

  onSwitchDialogBackdropClick(event: MouseEvent): void {
    const dlg = this.switchUserDialogRef?.nativeElement;
    if (dlg && event.target === dlg) {
      this.closeSwitchUserModal();
    }
  }

  onDevEmailInput(event: Event): void {
    const value = (event.target as HTMLInputElement).value;
    this.devEmailDraft.set(value);
    this.devEmailEdited.set(true);
    if (this.devEmailError() && this.auth.isValidEmail(value)) {
      this.devEmailError.set('');
    }
  }

  onDevEmailBlur(): void {
    if (!this.devEmailEdited()) {
      return;
    }
    const trimmed = this.devEmailDraft().trim();
    if (trimmed && !this.auth.isValidEmail(trimmed)) {
      this.devEmailError.set('Enter a valid email address (for example, reviewer@company.com).');
    }
  }

  selectQuickDevUser(email: string): void {
    this.devEmailDraft.set(email);
    this.devEmailError.set('');
    this.quickSignInDev(email);
  }

  submitSwitchDevUser(event: Event): void {
    event.preventDefault();
    const email = this.devEmailDraft().trim().toLowerCase();
    if (!this.auth.isValidEmail(email)) {
      this.devEmailError.set('Enter a valid email address (for example, reviewer@company.com).');
      this.devEmailInputRef?.nativeElement.focus();
      return;
    }
    this.devEmailError.set('');
    this.quickSignInDev(email);
  }

  quickSignInDev(email: string | null): void {
    this.auth.switchDevUser(email).subscribe({
      next: (me) => {
        this.closeSwitchUserModal();
        this.announce(`Signed in as ${me.email}`);
      },
      error: (err: unknown) => {
        const msg = err instanceof Error ? err.message : 'Failed to switch local development user.';
        this.devEmailError.set(msg);
        this.devEmailInputRef?.nativeElement.focus();
      }
    });
  }

  // --- PWA Modal Handlers ---

  openPwaModal(): void {
    const dlg = this.pwaDialogRef?.nativeElement;
    if (dlg && !dlg.open) {
      this.pwa.modalOpen.set(true);
      dlg.showModal();
    }
  }

  closePwaModal(): void {
    const dlg = this.pwaDialogRef?.nativeElement;
    if (dlg?.open) {
      dlg.close();
    }
    this.pwa.modalOpen.set(false);
  }

  onPwaDialogClosed(): void {
    this.pwa.modalOpen.set(false);
  }

  onDialogBackdropClick(event: MouseEvent): void {
    const dlg = this.pwaDialogRef?.nativeElement;
    if (dlg && event.target === dlg) {
      this.closePwaModal();
    }
  }

  installApp(): void {
    void this.pwa.promptInstall();
    this.closePwaModal();
    this.mobileMenuOpen.set(false);
  }

  // --- Private Popover / Focus Helpers ---

  private closeAccountMenu(opts: { fromPointer: boolean; restoreFocus?: boolean }): void {
    const popover = this.accountMenuPopoverRef?.nativeElement;
    const trigger = this.accountTriggerRef?.nativeElement;
    if (!popover || !this.isPopoverOpen(popover)) {
      return;
    }
    if (opts.restoreFocus !== false && trigger) {
      this.focusElement(trigger, !opts.fromPointer);
    }
    this.hidePopoverElement(popover);
  }

  private focusFirstMenuItem(): void {
    const items = this.getEnabledMenuItems();
    if (items.length > 0) {
      items[0].focus({ preventScroll: true });
    }
  }

  private getEnabledMenuItems(): HTMLButtonElement[] {
    const group = this.accountFocusGroupRef?.nativeElement;
    if (!group) {
      return [];
    }
    return Array.from(group.querySelectorAll('button')).filter(
      (btn) => btn.closest('[focusgroup]') === group && !btn.disabled && btn.getAttribute('aria-disabled') !== 'true'
    );
  }

  private applyFocusgroupFallbackRoles(): void {
    if (this.supportsNativeFocusgroup()) {
      return;
    }
    const group = this.accountFocusGroupRef?.nativeElement;
    if (!group) {
      return;
    }
    group.setAttribute('role', 'menu');
    group.querySelectorAll('button:not([role])').forEach((item) => {
      item.setAttribute('role', 'menuitem');
    });
  }

  private positionMenuFallback(popover: HTMLElement, trigger: HTMLElement): void {
    if (typeof window === 'undefined') {
      return;
    }
    const triggerRect = trigger.getBoundingClientRect();
    const menuRect = popover.getBoundingClientRect();
    const menuWidth = menuRect.width || 288;
    const menuHeight = menuRect.height || 180;
    const margin = 8;

    let left = triggerRect.right - menuWidth;
    if (left < margin) {
      left = Math.min(triggerRect.left, Math.max(margin, window.innerWidth - menuWidth - margin));
    }
    if (left + menuWidth > window.innerWidth - margin) {
      left = Math.max(margin, window.innerWidth - menuWidth - margin);
    }

    let top = triggerRect.bottom + 6;
    if (top + menuHeight > window.innerHeight - margin && triggerRect.top - menuHeight - 6 >= margin) {
      top = triggerRect.top - menuHeight - 6;
    }

    popover.style.left = `${Math.round(left)}px`;
    popover.style.top = `${Math.round(top)}px`;
  }

  private openPopoverWithSource(popover: HTMLElement, source: HTMLElement): void {
    const anyPopover = popover as HTMLElement & {
      showPopover?: (options?: { source?: HTMLElement }) => void;
    };
    if (typeof anyPopover.showPopover === 'function') {
      try {
        anyPopover.showPopover({ source });
      } catch {
        anyPopover.showPopover();
      }
      return;
    }
    popover.classList.add(':popover-open');
    this.onAccountPopoverToggle({ newState: 'open' } as unknown as Event);
  }

  private hidePopoverElement(popover?: HTMLElement): void {
    if (!popover || !this.isPopoverOpen(popover)) {
      return;
    }
    const anyPopover = popover as HTMLElement & { hidePopover?: () => void };
    if (typeof anyPopover.hidePopover === 'function') {
      anyPopover.hidePopover();
      return;
    }
    popover.classList.remove(':popover-open');
    this.onAccountPopoverToggle({ newState: 'closed' } as unknown as Event);
  }

  private isPopoverOpen(popover: HTMLElement): boolean {
    try {
      if (popover.matches(':popover-open')) {
        return true;
      }
    } catch {
      // Older engines without :popover-open pseudo-class
    }
    return popover.classList.contains(':popover-open');
  }

  private focusElement(el: HTMLElement, focusVisible: boolean): void {
    try {
      (el as HTMLElement & { focus: (opts?: FocusOptions & { focusVisible?: boolean }) => void }).focus({
        preventScroll: true,
        focusVisible
      });
    } catch {
      el.focus({ preventScroll: true });
    }
  }

  private supportsNativePopover(): boolean {
    return typeof HTMLElement !== 'undefined' && Object.hasOwn(HTMLElement.prototype, 'popover');
  }

  private supportsInvokerCommands(): boolean {
    return typeof HTMLButtonElement !== 'undefined' && 'commandForElement' in HTMLButtonElement.prototype;
  }

  private supportsNativeFocusgroup(): boolean {
    return typeof HTMLElement !== 'undefined' && 'focusGroup' in HTMLElement.prototype;
  }

  private supportsAnchorPositioning(): boolean {
    return typeof CSS !== 'undefined' && typeof CSS.supports === 'function' && CSS.supports('position-area', 'block-end');
  }

  private announce(msg: string): void {
    this.authAnnouncement.set(msg);
  }
}
