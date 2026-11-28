import { Component, ElementRef, ViewChild, inject, input, signal } from '@angular/core';
import { PwaService } from '../../core/services/pwa.service';

/**
 * Clone URL + Copy + "Git Auth (IAP)" button and its help dialog (GITS-14).
 * Lives right-aligned in the code page branch toolbar.
 */
@Component({
  selector: 'app-repo-clone-bar',
  standalone: true,
  template: `
    <div class="flex items-center gap-2 min-w-0 max-w-full" data-testid="repo-clone-bar">
        <div class="flex items-center gap-1.5 min-w-0 bg-faint border border-border rounded pl-2 pr-1 py-0.5 text-[11px]">
          <span class="text-muted-foreground font-medium shrink-0">HTTP</span>
          <code class="code-font text-foreground select-all truncate min-w-0 max-w-[9rem] sm:max-w-[14rem] xl:max-w-[18rem]"
                [title]="cloneUrl(owner(), repo())"
                data-testid="repo-clone-url">{{ cloneUrl(owner(), repo()) }}</code>
          <button type="button" (click)="copyCloneUrl(owner(), repo())"
                  class="ot-btn outline xs shrink-0">
            {{ copied() ? 'Copied!' : 'Copy' }}
          </button>
        </div>

        <button type="button" (click)="openIapModal()"
                data-testid="git-auth-button"
                data-variant="secondary"
                class="ot-btn xs shrink-0 whitespace-nowrap">
          <span aria-hidden="true">🔑</span>
          <span>Git Auth (IAP)</span>
        </button>
      </div>

    <!-- Git IAP Authentication Native Modal Dialog -->
    <dialog #iapDialog
            aria-labelledby="iap-auth-dialog-title"
            (click)="onIapBackdropClick($event)"
            class="m-auto max-w-2xl w-[calc(100%-1.5rem)] p-0">
      <div class="p-4 sm:p-6 space-y-4 sm:space-y-5 text-left max-h-[88vh] overflow-y-auto">
        <div class="flex items-start justify-between gap-3">
          <div class="space-y-1">
            <div class="flex items-center space-x-2">
              <span aria-hidden="true" class="text-xl">🔑</span>
              <h2 id="iap-auth-dialog-title" class="text-base sm:text-lg font-semibold text-foreground">
                Git Authentication with Identity-Aware Proxy (IAP)
              </h2>
            </div>
            <p class="text-xs text-muted-foreground">
              When accessing Jynko Git Server behind Google Cloud IAP, Git operations require an authenticated Google user identity token. Use the <strong class="text-foreground">jynko</strong> CLI app to authenticate seamlessly.
            </p>
          </div>
          <button type="button" (click)="closeIapModal()"
                  aria-label="Close Git authentication dialog"
                  class="ot-btn ghost icon">
            ✕
          </button>
        </div>

          <!-- Step 1: Download the jynko CLI -->
          <div class="space-y-2 bg-faint border border-border rounded p-3 sm:p-4">
            <div class="flex items-center justify-between gap-2">
              <span class="text-xs font-semibold text-foreground">1. Download jynko CLI</span>
              @if (pwa.currentVersion(); as ver) {
                <span class="text-[11px] font-mono text-muted-foreground bg-card px-2 py-0.5 rounded border border-border">
                  v{{ ver.version }} ({{ ver.commit }})
                </span>
              } @else {
                <span class="text-[11px] text-muted-foreground">Zero dependencies</span>
              }
            </div>
            <p class="text-xs text-muted-foreground">Download the lightweight standalone binary for your operating system:</p>
            <div class="grid grid-cols-2 sm:grid-cols-4 gap-2 pt-1">
              @for (dl of downloads; track dl.file) {
                <a [href]="downloadUrl(dl.url)" [download]="dl.file"
                   class="flex flex-col items-center justify-center p-2.5 rounded bg-card hover:bg-accent border border-border text-center transition group">
                  <span aria-hidden="true" class="text-base mb-0.5">{{ dl.icon }}</span>
                  <span class="text-xs font-semibold text-foreground">{{ dl.name }}</span>
                  <span class="text-[10px] text-muted-foreground">{{ dl.arch }}</span>
                </a>
              }
            </div>
            <div class="pt-2 text-[11px] text-muted-foreground flex items-center justify-between">
              <span>Install to PATH (macOS / Linux):</span>
              <button type="button" (click)="copyText(installSnippet(), 'install')"
                      class="ot-btn outline xs">
                {{ copiedInstall() ? 'Copied!' : 'Copy install command' }}
              </button>
            </div>
            <pre class="ot-code code-font text-xs whitespace-pre-wrap">{{ installSnippet() }}</pre>
          </div>

          <!-- Step 2: Authenticate and Configure Git -->
          <div class="space-y-2 bg-faint border border-border rounded p-3 sm:p-4">
            <div class="flex items-center justify-between">
              <span class="text-xs font-semibold text-foreground">2. Login &amp; Configure Auto-Refreshing Git Auth (Run once)</span>
              <button type="button" (click)="copyText(jynkoSetupCmd(), 'setup')"
                      class="ot-btn outline xs">
                {{ copiedSetup() ? 'Copied!' : 'Copy Commands' }}
              </button>
            </div>
            <p class="text-xs text-muted-foreground">Opens your browser once for Google login and registers <code class="code-font bg-muted text-foreground px-1 py-0.5 rounded-xs border border-border">git-remote-jynko</code> so tokens refresh dynamically on every fetch, pull, and push:</p>
            <pre class="ot-code code-font text-xs whitespace-pre-wrap break-all sm:break-normal">{{ jynkoSetupCmd() }}</pre>
          </div>

          <!-- Step 3: Standard Git Clone / Push / Pull -->
          <div class="space-y-2 bg-faint border border-border rounded p-3 sm:p-4">
            <div class="flex items-center justify-between">
              <span class="text-xs font-semibold text-foreground">3. Clone a Repository Using Standard Git</span>
              <button type="button" (click)="copyText(standardGitCloneCmd(owner(), repo()), 'clone')"
                      class="ot-btn outline xs">
                {{ copiedClone() ? 'Copied!' : 'Copy Clone Command' }}
              </button>
            </div>
            <p class="text-xs text-muted-foreground">Standard <code class="code-font bg-muted text-foreground px-1 py-0.5 rounded-xs border border-border">git clone</code>, <code class="code-font bg-muted text-foreground px-1 py-0.5 rounded-xs border border-border">git pull</code>, and <code class="code-font bg-muted text-foreground px-1 py-0.5 rounded-xs border border-border">git push</code> work seamlessly across terminals and IDEs without expiring headers:</p>
            <pre class="ot-code code-font text-xs whitespace-pre-wrap break-all sm:break-normal">{{ standardGitCloneCmd(owner(), repo()) }}</pre>
          </div>

          <!-- Step 4: Push an Existing Local Repository (Add Remote) -->
          <div class="space-y-2 bg-faint border border-border rounded p-3 sm:p-4">
            <div class="flex items-center justify-between gap-2">
              <span class="text-xs font-semibold text-foreground">4. Push an Existing Local Repository (Add Remote)</span>
              <button type="button" (click)="copyText(existingRepoAddRemoteCmd(owner(), repo()), 'existing')"
                      class="ot-btn outline xs shrink-0">
                {{ copiedExisting() ? 'Copied!' : 'Copy Commands' }}
              </button>
            </div>
            <p class="text-xs text-muted-foreground">
              Already have a local Git repository? Add this repository as <code class="code-font bg-muted text-foreground px-1 py-0.5 rounded-xs border border-border">origin</code> (or use <code class="code-font bg-muted text-foreground px-1 py-0.5 rounded-xs border border-border">git remote set-url origin</code> if <code class="code-font bg-muted text-foreground px-1 py-0.5 rounded-xs border border-border">origin</code> already exists) and push all branches &amp; tags:
            </p>
            <pre class="ot-code code-font text-xs whitespace-pre-wrap break-all sm:break-normal">{{ existingRepoAddRemoteCmd(owner(), repo()) }}</pre>
          </div>

          <!-- Optional One-Off Clone / Per-Repo Local Setup -->
          <div class="space-y-2 bg-faint border border-border rounded p-3 sm:p-4">
            <div class="flex items-center justify-between gap-2">
              <span class="text-xs font-semibold text-foreground">Optional: One-Off Clone or Per-Repository Local Setup</span>
              <button type="button" (click)="copyText(repoConfigCmd(owner(), repo()), 'repoCfg')"
                      class="ot-btn outline xs shrink-0">
                {{ copiedRepoCfg() ? 'Copied!' : 'Copy Commands' }}
              </button>
            </div>
            <p class="text-xs text-muted-foreground">If you prefer not to modify <code class="code-font bg-muted text-foreground px-1 py-0.5 rounded-xs border border-border">~/.gitconfig</code> globally, configure auto-refreshing IAP auth strictly inside a cloned or existing repository with <code class="code-font bg-muted text-foreground px-1 py-0.5 rounded-xs border border-border">jynko setup-git --local</code>:</p>
            <pre class="ot-code code-font text-xs whitespace-pre-wrap break-all sm:break-normal">{{ repoConfigCmd(owner(), repo()) }}</pre>
          </div>

          <div class="ot-alert text-[11px] text-muted-foreground">
            💡 <strong class="text-foreground">Silent Auto-Refresh:</strong> The 1-hour ID token is refreshed automatically in the background (~150ms). You will never be interrupted by browser login popups during daily Git pushes and pulls.
          </div>

          <div class="flex justify-end pt-1">
            <button type="button" (click)="closeIapModal()"
                    class="ot-btn small">
              Done
            </button>
          </div>
      </div>
    </dialog>
  `
})
export class RepoCloneBarComponent {
  readonly pwa = inject(PwaService);

  readonly owner = input.required<string>();
  readonly repo = input.required<string>();

  @ViewChild('iapDialog') private iapDialogRef?: ElementRef<HTMLDialogElement>;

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
