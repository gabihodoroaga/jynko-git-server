import { Component, OnInit, inject, signal } from '@angular/core';
import { CommonModule } from '@angular/common';
import { FormsModule } from '@angular/forms';
import { Router } from '@angular/router';
import { ApiService } from '../../core/services/api.service';
import { CSRRepoInfo } from '../../core/models/api.models';
import { YokoIconComponent } from '../../shared/ui/yoko-icon.component';

@Component({
  selector: 'app-csr-import',
  standalone: true,
  imports: [CommonModule, FormsModule, YokoIconComponent],
  template: `
    <div class="space-y-6">
      <div class="bg-white border border-line rounded-lg p-6">
        <div class="flex flex-col md:flex-row md:items-center justify-between gap-4">
          <div>
            <div class="flex items-center flex-wrap gap-2">
              <app-yoko-icon name="cloudAccept" [size]="18" class="text-[#8C5A00]"></app-yoko-icon>
              <h1 class="text-base sm:text-lg font-semibold text-ink-1">Cloud Source Repositories (CSR) Migration &amp; Mirror Hub</h1>
              <span class="e-pill e-pill-warn">Pattern A write-through</span>
            </div>
            <p class="text-xs text-ink-2 mt-1">
              Discover repositories in Google Cloud Source Repositories, import all branches &amp; tags into GCS + Firestore, and optionally keep CSR synchronized on every push or PR merge.
            </p>
          </div>
          <form (ngSubmit)="discoverRepos()" class="flex flex-col sm:flex-row items-stretch sm:items-center gap-2">
            <input type="text" name="gcpProject" [(ngModel)]="gcpProject" placeholder="GCP Project ID (e.g. my-gcp-project)" required
                   class="e-input w-full sm:w-64" />
            <button type="submit" [disabled]="loading()"
                    class="e-btn e-btn-primary whitespace-nowrap">
              {{ loading() ? 'Scanning…' : 'List CSR repos' }}
            </button>
          </form>
        </div>
      </div>

      @if (errorMsg()) {
        <div class="p-4 rounded-md bg-[#FFF5F5] border border-[#FAD1D1] text-sm text-[#C92A2A]">
          {{ errorMsg() }}
        </div>
      }

      @if (csrRepos().length > 0) {
        <div class="bg-white border border-line rounded-lg overflow-hidden">
          <div class="px-5 py-3 border-b border-line-soft bg-surface-sub flex items-center justify-between">
            <span class="text-xs font-semibold text-ink-1">Discovered CSR repositories in <code class="font-mono">{{ gcpProject }}</code></span>
            <span class="text-xs text-ink-3">{{ csrRepos().length }} repository(s)</span>
          </div>
          <div class="table-scroll-container">
            <table class="w-full text-left border-collapse text-sm responsive-data-table">
              <thead>
                <tr class="border-b border-line-soft text-xs text-ink-3 bg-surface-sub">
                  <th class="py-2.5 px-4 font-medium">CSR repository</th>
                  <th class="py-2.5 px-4 font-medium">Remote URL</th>
                  <th class="py-2.5 px-4 font-medium">Status</th>
                  <th class="py-2.5 px-4 font-medium text-right">Action</th>
                </tr>
              </thead>
              <tbody class="divide-y divide-line-soft">
                @for (item of csrRepos(); track item.fullName) {
                  <tr class="hover:bg-surface-sub">
                    <td data-label="CSR repository" class="py-3 px-4 font-medium text-ink-1 font-mono">{{ item.name }}</td>
                    <td data-label="Remote URL" class="py-3 px-4 text-xs text-ink-3 font-mono truncate max-w-xs">{{ item.url }}</td>
                    <td data-label="Status" class="py-3 px-4">
                      @if (item.alreadyImported) {
                        <span class="e-pill e-pill-ok">
                          Imported ({{ item.importedRepoId }})
                        </span>
                      } @else {
                        <span class="e-pill e-pill-neutral">
                          Ready to import
                        </span>
                      }
                    </td>
                    <td data-label="Action" class="py-3 px-4 text-right">
                      <button type="button" (click)="prefillImport(item)"
                              class="e-btn-row">
                        Select for import
                      </button>
                    </td>
                  </tr>
                }
              </tbody>
            </table>
          </div>
        </div>
      }

      <!-- Direct / 1-Click Import Form -->
      <div class="bg-white border border-line rounded-lg p-6 max-w-2xl">
        <h2 class="text-base font-semibold text-ink-1 mb-1">Import CSR repository into jynko Git Server</h2>
        <p class="text-xs text-ink-2 mb-4">
          Clones <code class="font-mono">--bare</code> from Cloud Source Repositories, compacts initial packfiles to GCS, and records all branch/tag refs in Firestore.
        </p>

        <form (ngSubmit)="runImport()" class="space-y-4 text-sm">
          <div class="grid grid-cols-1 sm:grid-cols-2 gap-4">
            <div>
              <label class="block text-xs font-medium text-ink-1 mb-1">Source GCP project ID</label>
              <input type="text" name="importProject" [(ngModel)]="importForm.gcpProject" required placeholder="my-gcp-project"
                     class="e-input" />
            </div>
            <div>
              <label class="block text-xs font-medium text-ink-1 mb-1">Source CSR repository name</label>
              <input type="text" name="csrRepoName" [(ngModel)]="importForm.csrRepoName" required placeholder="legacy-monorepo"
                     class="e-input" />
            </div>
            <div>
              <label class="block text-xs font-medium text-ink-1 mb-1">Target owner</label>
              <input type="text" name="owner" [(ngModel)]="importForm.owner" required
                     class="e-input" />
            </div>
            <div>
              <label class="block text-xs font-medium text-ink-1 mb-1">Target repository name</label>
              <input type="text" name="targetRepoName" [(ngModel)]="importForm.targetRepoName" required placeholder="legacy-monorepo"
                     class="e-input" />
            </div>
          </div>

          <div class="grid grid-cols-1 sm:grid-cols-2 gap-4">
            <div>
              <label class="block text-xs font-medium text-ink-1 mb-1">Description</label>
              <input type="text" name="description" [(ngModel)]="importForm.description" placeholder="Imported from CSR"
                     class="e-input" />
            </div>
            <div>
              <label class="block text-xs font-medium text-ink-1 mb-1">Visibility</label>
              <select name="visibility" [(ngModel)]="importForm.visibility" class="e-select">
                <option value="private">Private</option>
                <option value="internal">Internal</option>
              </select>
            </div>
          </div>

          <label class="flex items-start space-x-2.5 p-3 rounded-md bg-[#FFF9DB] border border-[#F3DF99] cursor-pointer">
            <input type="checkbox" name="enableWriteThroughMirror" [(ngModel)]="importForm.enableWriteThroughMirror" class="mt-0.5" />
            <span class="text-xs text-ink-1">
              <strong class="font-semibold text-[#8C5A00]">Enable Pattern A write-through mirror to CSR</strong><br />
              Automatically runs <code class="font-mono">git push --mirror</code> back to CSR after every push or Pull Request merge so legacy Cloud Build triggers continue firing seamlessly.
            </span>
          </label>

          <button type="submit" [disabled]="importing()" class="e-btn e-btn-primary">
            {{ importing() ? 'Importing repository…' : 'Import repository from CSR' }}
          </button>
        </form>
      </div>
    </div>
  `
})
export class CsrImportComponent implements OnInit {
  private readonly api = inject(ApiService);
  private readonly router = inject(Router);

  gcpProject = '';
  readonly csrRepos = signal<CSRRepoInfo[]>([]);
  readonly loading = signal<boolean>(false);
  readonly importing = signal<boolean>(false);
  readonly errorMsg = signal<string>('');

  importForm = {
    gcpProject: '',
    csrRepoName: '',
    owner: 'dev',
    targetRepoName: '',
    description: '',
    visibility: 'private',
    enableWriteThroughMirror: true
  };

  ngOnInit(): void {
    this.api.getMe().subscribe({
      next: (me) => {
        if (me.defaultOwner) {
          this.importForm.owner = me.defaultOwner;
        }
      }
    });
  }

  discoverRepos(): void {
    if (!this.gcpProject.trim()) {
      return;
    }
    this.loading.set(true);
    this.errorMsg.set('');
    this.api.listCSRRepos(this.gcpProject.trim()).subscribe({
      next: (res) => {
        this.csrRepos.set(res.repositories || []);
        this.importForm.gcpProject = this.gcpProject.trim();
        this.loading.set(false);
      },
      error: (err) => {
        this.errorMsg.set(err?.error?.error || 'Failed to list Cloud Source Repositories');
        this.loading.set(false);
      }
    });
  }

  prefillImport(item: CSRRepoInfo): void {
    this.importForm.gcpProject = item.gcpProject;
    this.importForm.csrRepoName = item.name;
    this.importForm.targetRepoName = item.name;
    this.importForm.description = `Migrated from CSR ${item.gcpProject}/${item.name}`;
  }

  runImport(): void {
    this.importing.set(true);
    this.errorMsg.set('');
    this.api.importCSRRepo(this.importForm).subscribe({
      next: (repo) => {
        this.importing.set(false);
        this.router.navigate(['/r', repo.owner, repo.name]);
      },
      error: (err) => {
        this.importing.set(false);
        this.errorMsg.set(err?.error?.error || 'Failed to import CSR repository');
      }
    });
  }
}
