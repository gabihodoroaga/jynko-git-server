import { Injectable, inject, signal } from '@angular/core';
import { ApiService } from './api.service';
import { BranchItem, Repository } from '../models/api.models';
import { sortBranchesDefaultFirst } from '../../shared/components/branch-select.component';

@Injectable({
  providedIn: 'root'
})
export class RepoContextService {
  private readonly api = inject(ApiService);

  readonly repository = signal<Repository | null>(null);
  readonly branches = signal<BranchItem[]>([]);
  readonly role = signal<string>('read');
  readonly loading = signal<boolean>(false);
  readonly error = signal<string>('');

  loadRepository(owner: string, repo: string): void {
    const cur = this.repository();
    if (!cur || cur.owner !== owner || cur.name !== repo) {
      this.loading.set(true);
    }
    this.error.set('');
    this.api.getRepo(owner, repo).subscribe({
      next: (res) => {
        this.repository.set(res.repository);
        this.branches.set(sortBranchesDefaultFirst(res.branches || []));
        this.role.set(res.role || 'read');
        this.loading.set(false);
      },
      error: (err) => {
        this.error.set(err?.error?.error || 'Failed to load repository');
        this.loading.set(false);
      }
    });
  }

  refreshBranches(owner: string, repo: string): void {
    this.api.listBranches(owner, repo).subscribe({
      next: (res) => this.branches.set(sortBranchesDefaultFirst(res.branches || []))
    });
  }
}
