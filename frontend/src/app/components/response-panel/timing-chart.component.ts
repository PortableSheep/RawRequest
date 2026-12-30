import { ChangeDetectionStrategy, Component, computed, input } from '@angular/core';
import type { TimingBreakdown } from '../../models/http.models';
import { timingRows } from './response-panel.logic';

@Component({
  selector: 'app-timing-chart',
  changeDetection: ChangeDetectionStrategy.OnPush,
  styleUrls: ['./timing-chart.component.scss'],
  template: `
    @for (row of rows(); track row.label) {
      <div class="timing__row">
        <span>{{ row.label }}</span>
        <div class="timing__track"><div class="timing__bar" [attr.data-phase]="row.phase" [style.left.%]="row.start" [style.width.%]="row.width"></div></div>
        <span class="timing__value">{{ row.ms }} ms</span>
      </div>
    } @empty {
      <p class="timing__empty">Every phase took less than a millisecond.</p>
    }
    <p class="timing__total">Total: {{ timing().total }} ms</p>
  `,
})
export class TimingChartComponent {
  readonly timing = input.required<TimingBreakdown>();
  readonly rows = computed(() => timingRows(this.timing()));
}
