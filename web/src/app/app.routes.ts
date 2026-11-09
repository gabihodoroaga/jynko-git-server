import { Routes } from '@angular/router';
import { DashboardComponent } from './features/dashboard/dashboard.component';
import { RepoCreateComponent } from './features/repo-create/repo-create.component';
import { CsrImportComponent } from './features/csr-import/csr-import.component';
import { RepoShellComponent } from './features/repo/repo-shell.component';
import { CodeBrowserComponent } from './features/repo/code-browser/code-browser.component';
import { CompareComponent } from './features/repo/compare/compare.component';
import { PullsListComponent } from './features/repo/pulls/pulls-list.component';
import { PullDetailComponent } from './features/repo/pulls/pull-detail.component';
import { RepoSettingsComponent } from './features/repo/settings/repo-settings.component';

export const routes: Routes = [
  { path: '', component: DashboardComponent },
  { path: 'new', component: RepoCreateComponent },
  { path: 'repos/new', redirectTo: 'new' },
  { path: 'csr/import', component: CsrImportComponent },
  {
    path: 'r/:owner/:repo',
    component: RepoShellComponent,
    children: [
      { path: '', component: CodeBrowserComponent },
      { path: 'compare', component: CompareComponent },
      { path: 'pulls', component: PullsListComponent },
      { path: 'pulls/:number', component: PullDetailComponent },
      { path: 'settings', component: RepoSettingsComponent }
    ]
  },
  { path: '**', redirectTo: '' }
];
