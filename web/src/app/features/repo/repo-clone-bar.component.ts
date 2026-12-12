import { Component, ElementRef, ViewChild, inject, input, signal } from '@angular/core';
import { PwaService } from '../../core/services/pwa.service';
import { YokoIconComponent } from '../../shared/ui/yoko-icon.component';
import { copyToClipboard } from '../../shared/utils/clipboard';

type CopyKey = 'setup' | 'clone' | 'existing' | 'repoCfg' | 'install';

/**
 * Clone URL + Copy + "Git Auth" button and its help dialog (GITS-14, GITS-30).
 * Lives right-aligned in the code page branch toolbar.
 */
@Component({
  selector: 'app-repo-clone-bar',
  standalone: true,
  imports: [YokoIconComponent],
  template: `
    <div class="flex items-center gap-2 min-w-0 max-w-full" data-testid="repo-clone-bar">
        <div class="flex items-center gap-1.5 min-w-0 bg-surface-sub border border-line rounded-md pl-2.5 pr-1 py-1 text-xs">
          <span class="text-ink-3 font-medium shrink-0">HTTP</span>
          <!-- GITS-37: show only "owner/repo.git"; the full clone URL is the tooltip and what Copy copies -->
          <code class="font-mono text-ink-1 truncate min-w-0 max-w-[9rem] sm:max-w-[14rem] xl:max-w-[18rem]"
                [title]="cloneUrl(owner(), repo())"
                [attr.aria-label]="'Clone URL ' + cloneUrl(owner(), repo())"
                data-testid="repo-clone-url">{{ clonePath(owner(), repo()) }}</code>
          <button type="button" (click)="copyCloneUrl(owner(), repo())"
                  [title]="'Copy ' + cloneUrl(owner(), repo())"
                  data-testid="repo-clone-copy"
                  class="e-btn-row min-h-6 px-2 py-0.5 text-[11px] shrink-0">
            <app-yoko-icon [name]="copied() ? 'check' : 'copy'" [size]="14"></app-yoko-icon>
            <span>{{ copied() ? 'Copied' : 'Copy' }}</span>
          </button>
        </div>

        <button type="button" (click)="openIapModal()"
                data-testid="git-auth-button"
                class="e-btn e-btn-primary min-h-8 px-2.5 py-1 text-xs shrink-0 whitespace-nowrap">
          <app-yoko-icon name="user" [size]="15"></app-yoko-icon>
          <span>Git Auth</span>
        </button>
      </div>

    <!-- Git IAP Authentication Native Modal Dialog -->
    <dialog #iapDialog
            aria-labelledby="iap-auth-dialog-title"
            (click)="onIapBackdropClick($event)"
            class="m-auto rounded-lg border border-line max-w-2xl w-[calc(100%-1.5rem)] p-0 bg-white text-ink-1 overflow-hidden">
      <div class="px-5 py-3.5 bg-surface-sub border-b border-line-soft flex items-start justify-between gap-3">
        <div class="space-y-0.5">
          <div class="flex items-center space-x-2">
            <app-yoko-icon name="user" [size]="18" class="text-accent-hover"></app-yoko-icon>
            <h2 id="iap-auth-dialog-title" class="text-sm sm:text-base font-semibold text-ink-1">
              Git authentication with Identity-Aware Proxy (IAP)
            </h2>
          </div>
          <p class="text-xs text-ink-3">
            When accessing jynko Git Server behind Google Cloud IAP, Git operations require an authenticated Google user identity token.
          </p>
        </div>
        <button type="button" (click)="closeIapModal()"
                aria-label="Close Git authentication dialog"
                class="min-h-8 min-w-8 text-ink-3 hover:text-ink-1 p-1 rounded-md hover:bg-surface-chip transition cursor-pointer inline-flex items-center justify-center">
          <app-yoko-icon name="cross" [size]="16"></app-yoko-icon>
        </button>
      </div>

      <div class="p-4 sm:p-6 space-y-4 text-left max-h-[82vh] overflow-y-auto">
          <!-- Step 1: Download the jynko CLI -->
          <div class="space-y-2 bg-surface-sub border border-line-soft rounded-md p-3 sm:p-4">
            <div class="flex items-center justify-between gap-2">
              <span class="text-xs font-semibold text-ink-1">1. Download jynko CLI</span>
              @if (pwa.currentVersion(); as ver) {
                <span class="text-[11px] font-mono text-ink-2 bg-white px-2 py-0.5 rounded-sm border border-line-soft">
                  v{{ ver.version }} ({{ ver.commit }})
                </span>
              } @else {
                <span class="text-[11px] text-ink-3">Zero dependencies</span>
              }
            </div>
            <p class="text-xs text-ink-2">Download the lightweight standalone binary for your operating system:</p>
            <div class="grid grid-cols-2 sm:grid-cols-4 gap-2 pt-1">
              @for (dl of downloads; track dl.file) {
                <a [href]="downloadUrl(dl.url)" [download]="dl.file"
                   class="flex flex-col items-center justify-center p-2.5 rounded-md bg-white hover:bg-surface-sub border border-line text-center transition group">
                  <app-yoko-icon name="desktop" [size]="18" class="text-ink-2 group-hover:text-accent-hover mb-1"></app-yoko-icon>
                  <span class="text-xs font-semibold text-ink-1 group-hover:text-accent-hover">{{ dl.name }}</span>
                  <span class="text-[10px] text-ink-3 font-mono">{{ dl.arch }}</span>
                </a>
              }
            </div>
            <div class="pt-2 text-[11px] text-ink-3">Install to PATH (macOS / Linux):</div>
            <div class="relative" data-testid="git-auth-snippet">
              <pre class="font-mono text-xs bg-[#181C24] text-[#E5E7EB] p-2.5 pr-10 rounded-md overflow-x-auto whitespace-pre-wrap">{{ installSnippet() }}</pre>
              <button type="button" (click)="copyText(installSnippet(), 'install')"
                      [attr.aria-label]="copiedKey() === 'install' ? 'Copied' : 'Copy install command'"
                      [title]="copiedKey() === 'install' ? 'Copied' : 'Copy install command'"
                      data-testid="git-auth-copy"
                      class="absolute top-1.5 right-1.5 min-h-7 min-w-7 inline-flex items-center justify-center rounded-md text-[#9CA3AF] hover:text-white hover:bg-white/10 transition cursor-pointer">
                <app-yoko-icon [name]="copiedKey() === 'install' ? 'check' : 'copy'" [size]="15"></app-yoko-icon>
              </button>
            </div>
          </div>

          <!-- Step 2: Authenticate and Configure Git -->
          <div class="space-y-2 bg-surface-sub border border-line-soft rounded-md p-3 sm:p-4">
            <div class="flex items-center justify-between">
              <span class="text-xs font-semibold text-ink-1">2. Login &amp; configure auto-refreshing Git auth (run once)</span>
            </div>
            <p class="text-xs text-ink-2">Opens your browser once for Google login and registers <code class="font-mono bg-white px-1 py-0.5 rounded-sm border border-line-soft">git-remote-jynko</code> so tokens refresh dynamically on every fetch, pull, and push:</p>
            <div class="relative" data-testid="git-auth-snippet">
              <pre class="font-mono text-xs bg-[#181C24] text-[#E5E7EB] p-3 pr-10 rounded-md overflow-x-auto whitespace-pre-wrap break-all sm:break-normal">{{ jynkoSetupCmd() }}</pre>
              <button type="button" (click)="copyText(jynkoSetupCmd(), 'setup')"
                      [attr.aria-label]="copiedKey() === 'setup' ? 'Copied' : 'Copy setup commands'"
                      [title]="copiedKey() === 'setup' ? 'Copied' : 'Copy setup commands'"
                      data-testid="git-auth-copy"
                      class="absolute top-1.5 right-1.5 min-h-7 min-w-7 inline-flex items-center justify-center rounded-md text-[#9CA3AF] hover:text-white hover:bg-white/10 transition cursor-pointer">
                <app-yoko-icon [name]="copiedKey() === 'setup' ? 'check' : 'copy'" [size]="15"></app-yoko-icon>
              </button>
            </div>
          </div>

          <!-- Step 3: Standard Git Clone / Push / Pull -->
          <div class="space-y-2 bg-surface-sub border border-line-soft rounded-md p-3 sm:p-4">
            <div class="flex items-center justify-between">
              <span class="text-xs font-semibold text-ink-1">3. Clone a repository using standard Git</span>
            </div>
            <p class="text-xs text-ink-2">Standard <code class="font-mono bg-white px-1 py-0.5 rounded-sm border border-line-soft">git clone</code>, <code class="font-mono bg-white px-1 py-0.5 rounded-sm border border-line-soft">git pull</code>, and <code class="font-mono bg-white px-1 py-0.5 rounded-sm border border-line-soft">git push</code> work seamlessly across terminals and IDEs without expiring headers:</p>
            <div class="relative" data-testid="git-auth-snippet">
              <pre class="font-mono text-xs bg-[#181C24] text-[#E5E7EB] p-3 pr-10 rounded-md overflow-x-auto whitespace-pre-wrap break-all sm:break-normal">{{ standardGitCloneCmd(owner(), repo()) }}</pre>
              <button type="button" (click)="copyText(standardGitCloneCmd(owner(), repo()), 'clone')"
                      [attr.aria-label]="copiedKey() === 'clone' ? 'Copied' : 'Copy clone command'"
                      [title]="copiedKey() === 'clone' ? 'Copied' : 'Copy clone command'"
                      data-testid="git-auth-copy"
                      class="absolute top-1.5 right-1.5 min-h-7 min-w-7 inline-flex items-center justify-center rounded-md text-[#9CA3AF] hover:text-white hover:bg-white/10 transition cursor-pointer">
                <app-yoko-icon [name]="copiedKey() === 'clone' ? 'check' : 'copy'" [size]="15"></app-yoko-icon>
              </button>
            </div>
          </div>

          <!-- Step 4: Push an Existing Local Repository (Add Remote) -->
          <div class="space-y-2 bg-surface-sub border border-line-soft rounded-md p-3 sm:p-4">
            <div class="flex items-center justify-between gap-2">
              <span class="text-xs font-semibold text-ink-1">4. Push an existing local repository (add remote)</span>
            </div>
            <p class="text-xs text-ink-2">
              Already have a local Git repository? Add this repository as <code class="font-mono bg-white px-1 py-0.5 rounded-sm border border-line-soft">origin</code> (or use <code class="font-mono bg-white px-1 py-0.5 rounded-sm border border-line-soft">git remote set-url origin</code> if <code class="font-mono bg-white px-1 py-0.5 rounded-sm border border-line-soft">origin</code> already exists) and push all branches &amp; tags:
            </p>
            <div class="relative" data-testid="git-auth-snippet">
              <pre class="font-mono text-xs bg-[#181C24] text-[#E5E7EB] p-3 pr-10 rounded-md overflow-x-auto whitespace-pre-wrap break-all sm:break-normal">{{ existingRepoAddRemoteCmd(owner(), repo()) }}</pre>
              <button type="button" (click)="copyText(existingRepoAddRemoteCmd(owner(), repo()), 'existing')"
                      [attr.aria-label]="copiedKey() === 'existing' ? 'Copied' : 'Copy add remote commands'"
                      [title]="copiedKey() === 'existing' ? 'Copied' : 'Copy add remote commands'"
                      data-testid="git-auth-copy"
                      class="absolute top-1.5 right-1.5 min-h-7 min-w-7 inline-flex items-center justify-center rounded-md text-[#9CA3AF] hover:text-white hover:bg-white/10 transition cursor-pointer">
                <app-yoko-icon [name]="copiedKey() === 'existing' ? 'check' : 'copy'" [size]="15"></app-yoko-icon>
              </button>
            </div>
          </div>

          <!-- Optional One-Off Clone / Per-Repo Local Setup -->
          <div class="space-y-2 bg-surface-sub border border-line-soft rounded-md p-3 sm:p-4">
            <div class="flex items-center justify-between gap-2">
              <span class="text-xs font-semibold text-ink-1">Optional: One-off clone or per-repository local setup</span>
            </div>
            <p class="text-xs text-ink-2">If you prefer not to modify <code class="font-mono bg-white px-1 py-0.5 rounded-sm border border-line-soft">~/.gitconfig</code> globally, configure auto-refreshing IAP auth strictly inside a cloned or existing repository with <code class="font-mono bg-white px-1 py-0.5 rounded-sm border border-line-soft">jynko setup-git --local</code>:</p>
            <div class="relative" data-testid="git-auth-snippet">
              <pre class="font-mono text-xs bg-[#181C24] text-[#E5E7EB] p-3 pr-10 rounded-md overflow-x-auto whitespace-pre-wrap break-all sm:break-normal">{{ repoConfigCmd(owner(), repo()) }}</pre>
              <button type="button" (click)="copyText(repoConfigCmd(owner(), repo()), 'repoCfg')"
                      [attr.aria-label]="copiedKey() === 'repoCfg' ? 'Copied' : 'Copy local setup commands'"
                      [title]="copiedKey() === 'repoCfg' ? 'Copied' : 'Copy local setup commands'"
                      data-testid="git-auth-copy"
                      class="absolute top-1.5 right-1.5 min-h-7 min-w-7 inline-flex items-center justify-center rounded-md text-[#9CA3AF] hover:text-white hover:bg-white/10 transition cursor-pointer">
                <app-yoko-icon [name]="copiedKey() === 'repoCfg' ? 'check' : 'copy'" [size]="15"></app-yoko-icon>
              </button>
            </div>
          </div>

          <div class="text-xs text-ink-2 bg-accent-wash border border-accent-line rounded-md p-3 flex items-start gap-2">
            <app-yoko-icon name="info" [size]="16" class="text-accent-hover mt-0.5"></app-yoko-icon>
            <span><strong class="font-semibold text-ink-1">Silent auto-refresh:</strong> The 1-hour ID token is refreshed automatically in the background (~150ms). You will never be interrupted by browser login popups during daily Git pushes and pulls.</span>
          </div>

          <div class="flex justify-end pt-1">
            <button type="button" (click)="closeIapModal()" class="e-btn e-btn-outline text-xs">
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
  /** GITS-30: key of the instruction snippet whose copy icon was just clicked (shows a check briefly). */
  readonly copiedKey = signal<CopyKey | null>(null);
  private copiedTimer?: ReturnType<typeof setTimeout>;

  readonly downloads = [
    { name: 'macOS (Apple Silicon)', arch: 'ARM64', url: '/downloads/jynko-darwin-arm64', file: 'jynko-darwin-arm64' },
    { name: 'macOS (Intel)', arch: 'x64', url: '/downloads/jynko-darwin-amd64', file: 'jynko-darwin-amd64' },
    { name: 'Windows', arch: 'x64', url: '/downloads/jynko-windows-amd64.exe', file: 'jynko-windows-amd64.exe' },
    { name: 'Linux', arch: 'x64', url: '/downloads/jynko-linux-amd64', file: 'jynko-linux-amd64' },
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

  /** GITS-37: short display form of the clone URL ("owner/repo.git"), without the server base address. */
  clonePath(owner: string, repo: string): string {
    return `${owner}/${repo}.git`;
  }

  cloneUrl(owner: string, repo: string): string {
    return `${this.originUrl()}/git/${this.clonePath(owner, repo)}`;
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

  /** GITS-30: shows the check icon only after the clipboard write actually succeeded. */
  async copyText(text: string, key: CopyKey): Promise<void> {
    if (!(await copyToClipboard(text))) return;
    this.copiedKey.set(key);
    clearTimeout(this.copiedTimer);
    this.copiedTimer = setTimeout(() => this.copiedKey.set(null), 1800);
  }

  async copyCloneUrl(owner: string, repo: string): Promise<void> {
    if (!(await copyToClipboard(this.cloneUrl(owner, repo)))) return;
    this.copied.set(true);
    setTimeout(() => this.copied.set(false), 1800);
  }
}
