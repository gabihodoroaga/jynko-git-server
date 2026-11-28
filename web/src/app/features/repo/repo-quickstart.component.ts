import { Component, computed, input, signal } from '@angular/core';

/**
 * "Quick setup" instructions for an empty repository (no commits yet).
 * Shown on both the Overview and the Code tab (GITS-12).
 */
@Component({
  selector: 'app-repo-quickstart',
  standalone: true,
  template: `
    <div class="bg-white border border-slate-200 rounded-xl p-6 shadow-xs space-y-5">
      <div class="flex flex-col sm:flex-row sm:items-center justify-between gap-3 pb-3 border-b border-slate-200">
        <div>
          <h3 class="text-base font-semibold text-slate-900">Quick Setup — Push Your First Commit</h3>
          <p class="text-xs text-slate-500 mt-0.5">This bare repository is initialized and ready to receive Git pushes over Smart HTTP.</p>
        </div>
        <div class="flex items-center space-x-1 bg-slate-100 p-0.5 rounded-lg text-xs font-medium">
          <button type="button"
                  (click)="setupMode.set('iap')"
                  [class]="setupMode() === 'iap' ? 'bg-white text-sky-700 shadow-xs' : 'text-slate-600 hover:text-slate-900'"
                  class="px-2.5 py-1 rounded-md transition cursor-pointer flex items-center gap-1">
            <span aria-hidden="true">🔑</span>
            <span>GCP IAP Auth</span>
          </button>
          <button type="button"
                  (click)="setupMode.set('standard')"
                  [class]="setupMode() === 'standard' ? 'bg-white text-slate-900 shadow-xs' : 'text-slate-600 hover:text-slate-900'"
                  class="px-2.5 py-1 rounded-md transition cursor-pointer">
            Standard / Dev
          </button>
        </div>
      </div>

      @if (setupMode() === 'iap') {
        <div class="space-y-4">
          <div class="space-y-1.5">
            <div class="flex items-center justify-between text-xs">
              <span class="font-semibold text-slate-800">1. Authenticate &amp; configure Git once</span>
              <button type="button" (click)="copySnippet(jynkoAuthCmd(), 'helper')"
                      class="px-2 py-0.5 rounded bg-slate-100 hover:bg-slate-200 text-slate-700 border border-slate-200 font-medium transition cursor-pointer">
                {{ copiedHelper() ? 'Copied!' : 'Copy Commands' }}
              </button>
            </div>
            <p class="text-xs text-slate-600">
              Runs one-time Google login and configures <code class="code-font bg-slate-100 px-1 py-0.5 rounded">git-remote-jynko</code> so tokens auto-refresh silently (~150ms) and never expire:
            </p>
            <pre class="code-font text-xs bg-slate-900 text-slate-100 p-3 rounded-lg overflow-x-auto whitespace-pre-wrap">{{ jynkoAuthCmd() }}</pre>
          </div>

          <div class="space-y-1.5">
            <div class="flex items-center justify-between text-xs">
              <span class="font-semibold text-slate-800">2. Create or clone a new repository</span>
              <button type="button" (click)="copySnippet(pushCommands(), 'push')"
                      class="px-2 py-0.5 rounded bg-slate-100 hover:bg-slate-200 text-slate-700 border border-slate-200 font-medium transition cursor-pointer">
                {{ copiedPush() ? 'Copied!' : 'Copy Commands' }}
              </button>
            </div>
            <pre class="code-font text-xs bg-slate-900 text-slate-100 p-4 rounded-lg overflow-x-auto whitespace-pre-wrap">{{ pushCommands() }}</pre>
          </div>

          <div class="space-y-1.5">
            <div class="flex items-center justify-between text-xs">
              <span class="font-semibold text-slate-800">3. Push an existing repository from the command line (Add Remote)</span>
              <button type="button" (click)="copySnippet(existingRepoCommands(), 'existing')"
                      class="px-2 py-0.5 rounded bg-slate-100 hover:bg-slate-200 text-slate-700 border border-slate-200 font-medium transition cursor-pointer">
                {{ copiedExisting() ? 'Copied!' : 'Copy Commands' }}
              </button>
            </div>
            <p class="text-xs text-slate-600">
              Run inside your existing local Git repository directory to link <code class="code-font bg-slate-100 px-1 py-0.5 rounded">origin</code> and push all branches &amp; tags:
            </p>
            <pre class="code-font text-xs bg-slate-900 text-slate-100 p-4 rounded-lg overflow-x-auto whitespace-pre-wrap">{{ existingRepoCommands() }}</pre>
          </div>

          <div class="text-[11px] text-slate-600 bg-sky-50/70 border border-sky-100 rounded-lg p-3 space-y-1">
            <div class="flex items-center justify-between">
              <span class="font-medium text-slate-800">💡 One-off clone without global ~/.gitconfig setup:</span>
              <button type="button" (click)="copySnippet(singleCloneCmd(), 'single')"
                      class="px-2 py-0.5 rounded bg-white hover:bg-slate-50 text-slate-700 border border-sky-200 font-medium transition cursor-pointer">
                {{ copiedSingle() ? 'Copied!' : 'Copy Single Command' }}
              </button>
            </div>
            <code class="code-font text-[11px] block text-slate-800 bg-white p-2 rounded border border-sky-200 select-all overflow-x-auto">{{ singleCloneCmd() }}</code>
          </div>
        </div>
      } @else {
        <div class="space-y-4">
          <div class="space-y-2">
            <div class="flex items-center justify-between text-xs">
              <span class="font-semibold text-slate-800">1. Clone and push initial commit</span>
              <button type="button" (click)="copySnippet(standardPushCommands(), 'push')"
                      class="px-2 py-0.5 rounded bg-slate-100 hover:bg-slate-200 text-slate-700 border border-slate-200 font-medium transition cursor-pointer">
                {{ copiedPush() ? 'Copied!' : 'Copy Commands' }}
              </button>
            </div>
            <pre class="code-font text-xs bg-slate-900 text-slate-100 p-4 rounded-lg overflow-x-auto whitespace-pre-wrap">{{ standardPushCommands() }}</pre>
          </div>

          <div class="space-y-2">
            <div class="flex items-center justify-between text-xs">
              <span class="font-semibold text-slate-800">2. Or push an existing repository (Add Remote)</span>
              <button type="button" (click)="copySnippet(existingRepoCommands(), 'existing')"
                      class="px-2 py-0.5 rounded bg-slate-100 hover:bg-slate-200 text-slate-700 border border-slate-200 font-medium transition cursor-pointer">
                {{ copiedExisting() ? 'Copied!' : 'Copy Commands' }}
              </button>
            </div>
            <pre class="code-font text-xs bg-slate-900 text-slate-100 p-4 rounded-lg overflow-x-auto whitespace-pre-wrap">{{ existingRepoCommands() }}</pre>
          </div>
        </div>
      }
    </div>
  `
})
export class RepoQuickstartComponent {
  readonly owner = input.required<string>();
  readonly repo = input.required<string>();
  readonly defaultBranch = input<string>('main');

  readonly origin = typeof window !== 'undefined' ? window.location.origin : 'http://localhost:8084';
  readonly setupMode = signal<'iap' | 'standard'>('iap');
  readonly copiedHelper = signal<boolean>(false);
  readonly copiedPush = signal<boolean>(false);
  readonly copiedExisting = signal<boolean>(false);
  readonly copiedSingle = signal<boolean>(false);

  private readonly remoteUrl = computed(() => `${this.origin}/git/${this.owner()}/${this.repo()}.git`);

  originHost(): string {
    try {
      return new URL(this.origin).host;
    } catch {
      return this.origin.replace(/^https?:\/\//, '');
    }
  }

  jynkoAuthCmd(): string {
    return `jynko login
jynko setup-git --host="${this.originHost()}"`;
  }

  singleCloneCmd(): string {
    return `git -c http.extraHeader="Authorization: Bearer $(jynko token)" clone ${this.remoteUrl()}`;
  }

  pushCommands(): string {
    return `git clone ${this.remoteUrl()}
cd ${this.repo()}
echo "# ${this.repo()}" > README.md
git add README.md
git commit -m "chore: initial commit"
git push -u origin ${this.defaultBranch()}`;
  }

  existingRepoCommands(): string {
    return `cd existing-repo
git remote add origin ${this.remoteUrl()}
git push -u origin --all
git push -u origin --tags`;
  }

  standardPushCommands(): string {
    return this.pushCommands();
  }

  copySnippet(text: string, type: 'helper' | 'push' | 'existing' | 'single'): void {
    if (typeof navigator === 'undefined' || !navigator.clipboard) {
      return;
    }
    navigator.clipboard.writeText(text);
    const flag = {
      helper: this.copiedHelper,
      push: this.copiedPush,
      existing: this.copiedExisting,
      single: this.copiedSingle
    }[type];
    flag.set(true);
    setTimeout(() => flag.set(false), 1800);
  }
}
