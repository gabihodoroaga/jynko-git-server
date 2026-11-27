import { Component, ElementRef, OnInit, ViewChild, computed, inject, signal } from '@angular/core';
import { CommonModule } from '@angular/common';
import { ActivatedRoute, IsActiveMatchOptions, RouterLink, RouterLinkActive, RouterOutlet } from '@angular/router';
import { PwaService } from '../../core/services/pwa.service';
import { RepoContextService } from '../../core/services/repo-context.service';
import { csrMirrorDetails, visibleRepoDescription } from '../../shared/utils/repo-header';

@Component({
  selector: 'app-repo-shell',
  standalone: true,
  imports: [CommonModule, RouterOutlet, RouterLink, RouterLinkActive],
  template: `
    @if (ctx.error()) {
      <div class="p-4 rounded-xl bg-rose-50 border border-rose-200 text-sm text-rose-700">
        {{ ctx.error() }}
      </div>
    } @else {
      @if (ctx.repository(); as repo) {
      <div class="space-y-5">
        <!-- Repository Header & Clone URL Bar -->
        <div class="bg-white border border-slate-200 rounded-xl p-4 sm:p-5 shadow-xs">
          <div class="flex flex-col lg:flex-row lg:items-center justify-between gap-3 lg:gap-4">
            <div class="space-y-1 min-w-0">
              <div class="flex items-center flex-wrap gap-2">
                <a [routerLink]="['/r', repo.owner, repo.name]" class="text-lg sm:text-xl font-bold text-slate-900 hover:text-sky-600 transition break-all">
                  {{ repo.owner }} <span class="text-slate-400 font-normal">/</span> {{ repo.name }}
                </a>
                <span class="px-2.5 py-0.5 text-xs rounded-full border font-medium shrink-0"
                      [class]="repo.visibility === 'internal' ? 'bg-sky-50 text-sky-700 border-sky-200' : 'bg-slate-100 text-slate-700 border-slate-200'">
                  {{ repo.visibility }}
                </span>
                <span class="px-2 py-0.5 text-[11px] rounded-full bg-emerald-50 text-emerald-700 border border-emerald-200 font-medium shrink-0">
                  Role: {{ ctx.role() }}
                </span>
                @if (csrDetails().length) {
                  <!-- GITS-13: compact CSR badge; details in a hover/focus tooltip -->
                  <span class="relative group shrink-0" data-testid="csr-mirror-badge">
                    <span tabindex="0"
                          aria-describedby="csr-mirror-tooltip"
                          class="px-2 py-0.5 text-[11px] rounded-full bg-amber-50 text-amber-800 border border-amber-200 font-medium cursor-help outline-none focus-visible:ring-2 focus-visible:ring-amber-400">
                      CSR Mirror
                    </span>
                    <span id="csr-mirror-tooltip" role="tooltip"
                          class="pointer-events-none invisible opacity-0 group-hover:visible group-hover:opacity-100 group-focus-within:visible group-focus-within:opacity-100 transition-opacity absolute left-0 top-full mt-1.5 z-40 w-max max-w-[min(22rem,80vw)] rounded-lg bg-slate-900 text-slate-100 text-[11px] leading-relaxed px-3 py-2 shadow-lg">
                      @for (line of csrDetails(); track line) {
                        <span class="block break-all">{{ line }}</span>
                      }
                    </span>
                  </span>
                }
              </div>
              @if (description()) {
                <p class="text-sm text-slate-600 break-words">{{ description() }}</p>
              }
            </div>

            <!-- Clone URL (compact) + Git Auth on one line -->
            <div class="flex items-center gap-2 min-w-0 max-w-full" data-testid="repo-clone-bar">
              <div class="flex items-center gap-1.5 min-w-0 bg-slate-50 border border-slate-200 rounded-lg pl-2 pr-1 py-1 text-[11px]">
                <span class="text-slate-500 font-medium shrink-0">HTTP</span>
                <code class="code-font text-slate-700 select-all truncate min-w-0 max-w-[9rem] sm:max-w-[14rem] xl:max-w-[18rem]"
                      [title]="cloneUrl(repo.owner, repo.name)"
                      data-testid="repo-clone-url">{{ cloneUrl(repo.owner, repo.name) }}</code>
                <button type="button" (click)="copyCloneUrl(repo.owner, repo.name)"
                        class="px-1.5 py-0.5 rounded bg-white hover:bg-slate-100 text-slate-700 border border-slate-200 font-medium transition cursor-pointer shrink-0">
                  {{ copied() ? 'Copied!' : 'Copy' }}
                </button>
              </div>

              <button type="button" (click)="openIapModal()"
                      data-testid="git-auth-button"
                      class="px-2 py-1 rounded-lg bg-sky-50 hover:bg-sky-100 text-sky-700 border border-sky-200 text-[11px] font-semibold transition cursor-pointer flex items-center gap-1 shrink-0 whitespace-nowrap">
                <span aria-hidden="true">🔑</span>
                <span>Git Auth (IAP)</span>
              </button>
            </div>
          </div>

          <!-- Git IAP Authentication Native Modal Dialog -->
          <dialog #iapDialog
                  aria-labelledby="iap-auth-dialog-title"
                  (click)="onIapBackdropClick($event)"
                  class="m-auto rounded-2xl border border-slate-200 shadow-2xl max-w-2xl w-[calc(100%-1.5rem)] p-0 bg-white text-slate-900">
            <div class="p-4 sm:p-6 space-y-4 sm:space-y-5 text-left max-h-[88vh] overflow-y-auto">
              <div class="flex items-start justify-between gap-3">
                <div class="space-y-1">
                  <div class="flex items-center space-x-2">
                    <span aria-hidden="true" class="text-xl">🔑</span>
                    <h2 id="iap-auth-dialog-title" class="text-base sm:text-lg font-bold text-slate-900">
                      Git Authentication with Identity-Aware Proxy (IAP)
                    </h2>
                  </div>
                  <p class="text-xs text-slate-500">
                    When accessing Jynko Git Server behind Google Cloud IAP, Git operations require an authenticated Google user identity token. Use the <strong class="text-slate-700">jynko</strong> CLI app to authenticate seamlessly.
                  </p>
                </div>
                <button type="button" (click)="closeIapModal()"
                        aria-label="Close Git authentication dialog"
                        class="min-h-8 min-w-8 text-slate-400 hover:text-slate-600 p-1 text-lg rounded-lg hover:bg-slate-100 transition cursor-pointer inline-flex items-center justify-center">
                  ✕
                </button>
              </div>

                <!-- Step 1: Download the jynko CLI -->
                <div class="space-y-2 bg-slate-50 border border-slate-200 rounded-xl p-3 sm:p-4">
                  <div class="flex items-center justify-between gap-2">
                    <span class="text-xs font-semibold text-slate-800">1. Download jynko CLI</span>
                    @if (pwa.currentVersion(); as ver) {
                      <span class="text-[11px] font-mono text-slate-600 bg-white px-2 py-0.5 rounded border border-slate-200">
                        v{{ ver.version }} ({{ ver.commit }})
                      </span>
                    } @else {
                      <span class="text-[11px] text-slate-500">Zero dependencies</span>
                    }
                  </div>
                  <p class="text-xs text-slate-600">Download the lightweight standalone binary for your operating system:</p>
                  <div class="grid grid-cols-2 sm:grid-cols-4 gap-2 pt-1">
                    @for (dl of downloads; track dl.file) {
                      <a [href]="downloadUrl(dl.url)" [download]="dl.file"
                         class="flex flex-col items-center justify-center p-2.5 rounded-lg bg-white hover:bg-slate-100 border border-slate-200 text-center transition group shadow-2xs hover:border-slate-300">
                        <span aria-hidden="true" class="text-base mb-0.5">{{ dl.icon }}</span>
                        <span class="text-xs font-semibold text-slate-800 group-hover:text-sky-600">{{ dl.name }}</span>
                        <span class="text-[10px] text-slate-400">{{ dl.arch }}</span>
                      </a>
                    }
                  </div>
                  <div class="pt-2 text-[11px] text-slate-500 flex items-center justify-between">
                    <span>Install to PATH (macOS / Linux):</span>
                    <button type="button" (click)="copyText(installSnippet(), 'install')"
                            class="px-2 py-0.5 text-[11px] rounded bg-white hover:bg-slate-100 text-slate-700 border border-slate-200 font-medium transition cursor-pointer">
                      {{ copiedInstall() ? 'Copied!' : 'Copy install command' }}
                    </button>
                  </div>
                  <pre class="code-font text-xs bg-slate-900 text-slate-100 p-2.5 rounded-lg overflow-x-auto whitespace-pre-wrap">{{ installSnippet() }}</pre>
                </div>

                <!-- Step 2: Authenticate and Configure Git -->
                <div class="space-y-2 bg-slate-50 border border-slate-200 rounded-xl p-3 sm:p-4">
                  <div class="flex items-center justify-between">
                    <span class="text-xs font-semibold text-slate-800">2. Login &amp; Configure Auto-Refreshing Git Auth (Run once)</span>
                    <button type="button" (click)="copyText(jynkoSetupCmd(), 'setup')"
                            class="px-2 py-0.5 text-xs rounded bg-white hover:bg-slate-100 text-slate-700 border border-slate-200 font-medium transition cursor-pointer">
                      {{ copiedSetup() ? 'Copied!' : 'Copy Commands' }}
                    </button>
                  </div>
                  <p class="text-xs text-slate-600">Opens your browser once for Google login and registers <code class="code-font bg-white px-1 py-0.5 rounded border border-slate-200">git-remote-jynko</code> so tokens refresh dynamically on every fetch, pull, and push:</p>
                  <pre class="code-font text-xs bg-slate-900 text-slate-100 p-3 rounded-lg overflow-x-auto whitespace-pre-wrap break-all sm:break-normal">{{ jynkoSetupCmd() }}</pre>
                </div>

                <!-- Step 3: Standard Git Clone / Push / Pull -->
                <div class="space-y-2 bg-slate-50 border border-slate-200 rounded-xl p-3 sm:p-4">
                  <div class="flex items-center justify-between">
                    <span class="text-xs font-semibold text-slate-800">3. Clone a Repository Using Standard Git</span>
                    <button type="button" (click)="copyText(standardGitCloneCmd(repo.owner, repo.name), 'clone')"
                            class="px-2 py-0.5 text-xs rounded bg-white hover:bg-slate-100 text-slate-700 border border-slate-200 font-medium transition cursor-pointer">
                      {{ copiedClone() ? 'Copied!' : 'Copy Clone Command' }}
                    </button>
                  </div>
                  <p class="text-xs text-slate-600">Standard <code class="code-font bg-white px-1 py-0.5 rounded border border-slate-200">git clone</code>, <code class="code-font bg-white px-1 py-0.5 rounded border border-slate-200">git pull</code>, and <code class="code-font bg-white px-1 py-0.5 rounded border border-slate-200">git push</code> work seamlessly across terminals and IDEs without expiring headers:</p>
                  <pre class="code-font text-xs bg-slate-900 text-slate-100 p-3 rounded-lg overflow-x-auto whitespace-pre-wrap break-all sm:break-normal">{{ standardGitCloneCmd(repo.owner, repo.name) }}</pre>
                </div>

                <!-- Step 4: Push an Existing Local Repository (Add Remote) -->
                <div class="space-y-2 bg-slate-50 border border-slate-200 rounded-xl p-3 sm:p-4">
                  <div class="flex items-center justify-between gap-2">
                    <span class="text-xs font-semibold text-slate-800">4. Push an Existing Local Repository (Add Remote)</span>
                    <button type="button" (click)="copyText(existingRepoAddRemoteCmd(repo.owner, repo.name), 'existing')"
                            class="px-2 py-0.5 text-xs rounded bg-white hover:bg-slate-100 text-slate-700 border border-slate-200 font-medium transition cursor-pointer shrink-0">
                      {{ copiedExisting() ? 'Copied!' : 'Copy Commands' }}
                    </button>
                  </div>
                  <p class="text-xs text-slate-600">
                    Already have a local Git repository? Add this repository as <code class="code-font bg-white px-1 py-0.5 rounded border border-slate-200">origin</code> (or use <code class="code-font bg-white px-1 py-0.5 rounded border border-slate-200">git remote set-url origin</code> if <code class="code-font bg-white px-1 py-0.5 rounded border border-slate-200">origin</code> already exists) and push all branches &amp; tags:
                  </p>
                  <pre class="code-font text-xs bg-slate-900 text-slate-100 p-3 rounded-lg overflow-x-auto whitespace-pre-wrap break-all sm:break-normal">{{ existingRepoAddRemoteCmd(repo.owner, repo.name) }}</pre>
                </div>

                <!-- Optional One-Off Clone / Per-Repo Local Setup -->
                <div class="space-y-2 bg-slate-50 border border-slate-200 rounded-xl p-3 sm:p-4">
                  <div class="flex items-center justify-between gap-2">
                    <span class="text-xs font-semibold text-slate-800">Optional: One-Off Clone or Per-Repository Local Setup</span>
                    <button type="button" (click)="copyText(repoConfigCmd(repo.owner, repo.name), 'repoCfg')"
                            class="px-2 py-0.5 text-xs rounded bg-white hover:bg-slate-100 text-slate-700 border border-slate-200 font-medium transition cursor-pointer shrink-0">
                      {{ copiedRepoCfg() ? 'Copied!' : 'Copy Commands' }}
                    </button>
                  </div>
                  <p class="text-xs text-slate-600">If you prefer not to modify <code class="code-font bg-white px-1 py-0.5 rounded border border-slate-200">~/.gitconfig</code> globally, configure auto-refreshing IAP auth strictly inside a cloned or existing repository with <code class="code-font bg-white px-1 py-0.5 rounded border border-slate-200">jynko setup-git --local</code>:</p>
                  <pre class="code-font text-xs bg-slate-900 text-slate-100 p-3 rounded-lg overflow-x-auto whitespace-pre-wrap break-all sm:break-normal">{{ repoConfigCmd(repo.owner, repo.name) }}</pre>
                </div>

                <div class="text-[11px] text-slate-600 bg-sky-50/70 border border-sky-100 rounded-lg p-3">
                  💡 <strong>Silent Auto-Refresh:</strong> The 1-hour ID token is refreshed automatically in the background (~150ms). You will never be interrupted by browser login popups during daily Git pushes and pulls.
                </div>

                <div class="flex justify-end pt-1">
                  <button type="button" (click)="closeIapModal()"
                          class="px-4 py-1.5 text-xs rounded-lg bg-slate-800 hover:bg-slate-900 text-white font-medium transition cursor-pointer">
                    Done
                  </button>
                </div>
            </div>
          </dialog>

          <!-- Instant Sub-Navigation Tabs (Horizontal swipeable on mobile) -->
          <div class="mt-4 sm:mt-5 pt-3 border-t border-slate-200 flex items-center space-x-1 overflow-x-auto scrollbar-none text-xs sm:text-sm -mx-4 px-4 sm:mx-0 sm:px-0">
            <a [routerLink]="['/r', repo.owner, repo.name]"
               [routerLinkActiveOptions]="overviewTabActiveOptions"
               routerLinkActive="bg-sky-50 text-sky-700 border-sky-200 font-semibold"
               data-testid="repo-tab-overview"
               class="whitespace-nowrap px-3 sm:px-3.5 py-1.5 rounded-lg border border-transparent text-slate-600 hover:text-slate-900 hover:bg-slate-50 transition">
              Overview
            </a>
            <a [routerLink]="['/r', repo.owner, repo.name, 'code']"
               [routerLinkActiveOptions]="codeTabActiveOptions"
               routerLinkActive="bg-sky-50 text-sky-700 border-sky-200 font-semibold"
               data-testid="repo-tab-code"
               class="whitespace-nowrap px-3 sm:px-3.5 py-1.5 rounded-lg border border-transparent text-slate-600 hover:text-slate-900 hover:bg-slate-50 transition">
              Code
            </a>
            <a [routerLink]="['/r', repo.owner, repo.name, 'pulls']"
               routerLinkActive="bg-sky-50 text-sky-700 border-sky-200 font-semibold"
               class="whitespace-nowrap px-3 sm:px-3.5 py-1.5 rounded-lg border border-transparent text-slate-600 hover:text-slate-900 hover:bg-slate-50 transition">
              Pull Requests
            </a>
            <a [routerLink]="['/r', repo.owner, repo.name, 'compare']"
               routerLinkActive="bg-sky-50 text-sky-700 border-sky-200 font-semibold"
               class="whitespace-nowrap px-3 sm:px-3.5 py-1.5 rounded-lg border border-transparent text-slate-600 hover:text-slate-900 hover:bg-slate-50 transition">
              Compare Branches
            </a>
            <a [routerLink]="['/r', repo.owner, repo.name, 'settings']"
               routerLinkActive="bg-sky-50 text-sky-700 border-sky-200 font-semibold"
               class="whitespace-nowrap px-3 sm:px-3.5 py-1.5 rounded-lg border border-transparent text-slate-600 hover:text-slate-900 hover:bg-slate-50 transition">
              Settings &amp; Governance
            </a>
          </div>
        </div>

        <router-outlet></router-outlet>
      </div>
      } @else {
        <div class="bg-white border border-slate-200 rounded-xl p-8 text-center text-sm text-slate-500">
          Loading repository...
        </div>
      }
    }
  `
})
export class RepoShellComponent implements OnInit {
  private readonly route = inject(ActivatedRoute);
  readonly ctx = inject(RepoContextService);
  readonly pwa = inject(PwaService);

  /** Overview tab: only the repository root (`?ref=` allowed), not its sub-pages. */
  readonly overviewTabActiveOptions: IsActiveMatchOptions = {
    paths: 'exact',
    queryParams: 'ignored',
    matrixParams: 'ignored',
    fragment: 'ignored'
  };

  /** Code tab stays active while browsing files/folders (`?path=&view=&ref=`). */
  readonly codeTabActiveOptions: IsActiveMatchOptions = {
    paths: 'exact',
    queryParams: 'ignored',
    matrixParams: 'ignored',
    fragment: 'ignored'
  };
  @ViewChild('iapDialog') private iapDialogRef?: ElementRef<HTMLDialogElement>;

  /** GITS-13: the auto-generated CSR import description is folded into the CSR Mirror tooltip. */
  readonly description = computed<string>(() => visibleRepoDescription(this.ctx.repository()));
  readonly csrDetails = computed<string[]>(() =>
    csrMirrorDetails(this.ctx.repository(), (iso) => {
      const d = new Date(iso);
      return Number.isNaN(d.getTime()) ? iso : d.toLocaleString();
    })
  );

  readonly copied = signal<boolean>(false);
  readonly copiedSetup = signal<boolean>(false);
  readonly copiedClone = signal<boolean>(false);
  readonly copiedExisting = signal<boolean>(false);
  readonly copiedRepoCfg = signal<boolean>(false);
  readonly copiedInstall = signal<boolean>(false);

  readonly downloads = [
    { name: 'macOS (Apple Silicon)', arch: 'ARM64', icon: '🍏', url: '/downloads/jynko-darwin-arm64', file: 'jynko-darwin-arm64' },
    { name: 'macOS (Intel)', arch: 'x64', icon: '🍏', url: '/downloads/jynko-darwin-amd64', file: 'jynko-darwin-amd64' },
    { name: 'Windows', arch: 'x64', icon: '🪟', url: '/downloads/jynko-windows-amd64.exe', file: 'jynko-windows-amd64.exe' },
    { name: 'Linux', arch: 'x64', icon: '🐧', url: '/downloads/jynko-linux-amd64', file: 'jynko-linux-amd64' },
  ];

  ngOnInit(): void {
    this.route.paramMap.subscribe((params) => {
      const owner = params.get('owner') || '';
      const repo = params.get('repo') || '';
      if (owner && repo) {
        this.ctx.loadRepository(owner, repo);
      }
    });
  }

  originUrl(): string {
    return typeof window !== 'undefined' ? window.location.origin : 'http://localhost:8084';
  }

  originHost(): string {
    const url = this.originUrl();
    try {
      return new URL(url).host;
    } catch {
      return url.replace(/^https?:\/\//, '');
    }
  }

  cloneUrl(owner: string, repo: string): string {
    return `${this.originUrl()}/git/${owner}/${repo}.git`;
  }

  downloadUrl(baseUrl: string): string {
    const ver = this.pwa.currentVersion();
    if (!ver?.buildId) {
      return baseUrl;
    }
    return `${baseUrl}?v=${encodeURIComponent(ver.buildId)}`;
  }

  installSnippet(): string {
    return `BIN=$([ "$(uname -s)" = "Linux" ] && echo jynko-linux-amd64 || ([ "$(uname -m)" = "arm64" ] && echo jynko-darwin-arm64 || echo jynko-darwin-amd64)); xattr -d com.apple.quarantine "$BIN" 2>/dev/null; chmod +x "$BIN" && sudo mkdir -p /usr/local/bin && sudo install -m 755 "$BIN" /usr/local/bin/jynko && sudo ln -sf /usr/local/bin/jynko /usr/local/bin/git-remote-jynko && rm -f "\${GOPATH:-$HOME/go}/bin/jynko" && hash -r && jynko version`;
  }

  jynkoSetupCmd(): string {
    return `jynko login
jynko status
jynko setup-git --host="${this.originHost()}"`;
  }

  openIapModal(): void {
    const dlg = this.iapDialogRef?.nativeElement;
    if (dlg && !dlg.open) {
      dlg.showModal();
    }
  }

  closeIapModal(): void {
    const dlg = this.iapDialogRef?.nativeElement;
    if (dlg?.open) {
      dlg.close();
    }
  }

  onIapBackdropClick(event: MouseEvent): void {
    const dlg = this.iapDialogRef?.nativeElement;
    if (dlg && event.target === dlg) {
      this.closeIapModal();
    }
  }

  standardGitCloneCmd(owner: string, repo: string): string {
    return `git clone ${this.cloneUrl(owner, repo)}`;
  }

  existingRepoAddRemoteCmd(owner: string, repo: string): string {
    const url = this.cloneUrl(owner, repo);
    return `cd existing-repo
git remote add origin ${url}
git push -u origin --all
git push -u origin --tags`;
  }

  repoConfigCmd(owner: string, repoName: string): string {
    const url = this.cloneUrl(owner, repoName);
    return `# New clone (local repo config only):
git -c http.extraHeader="Authorization: Bearer $(jynko token)" clone ${url}
cd ${repoName}
jynko setup-git --local

# Existing local repository (local repo config only):
cd existing-repo
git remote add origin ${url}
jynko setup-git --local
git push -u origin --all`;
  }

  copyText(text: string, type: 'setup' | 'clone' | 'existing' | 'repoCfg' | 'install'): void {
    if (typeof navigator !== 'undefined' && navigator.clipboard) {
      navigator.clipboard.writeText(text);
      if (type === 'setup') {
        this.copiedSetup.set(true);
        setTimeout(() => this.copiedSetup.set(false), 1800);
      } else if (type === 'clone') {
        this.copiedClone.set(true);
        setTimeout(() => this.copiedClone.set(false), 1800);
      } else if (type === 'existing') {
        this.copiedExisting.set(true);
        setTimeout(() => this.copiedExisting.set(false), 1800);
      } else if (type === 'repoCfg') {
        this.copiedRepoCfg.set(true);
        setTimeout(() => this.copiedRepoCfg.set(false), 1800);
      } else if (type === 'install') {
        this.copiedInstall.set(true);
        setTimeout(() => this.copiedInstall.set(false), 1800);
      }
    }
  }

  copyCloneUrl(owner: string, repo: string): void {
    const url = this.cloneUrl(owner, repo);
    if (typeof navigator !== 'undefined' && navigator.clipboard) {
      navigator.clipboard.writeText(url);
      this.copied.set(true);
      setTimeout(() => this.copied.set(false), 1800);
    }
  }
}
