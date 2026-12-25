/*
Copyright (C) 2023-2026 QuantumNous

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU Affero General Public License as
published by the Free Software Foundation, either version 3 of the
License, or (at your option) any later version.

This program is distributed in the hope that it will be useful,
but WITHOUT ANY WARRANTY; without even the implied warranty of
MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See the
GNU Affero General Public License for more details.

You should have received a copy of the GNU Affero General Public License
along with this program. If not, see <https://www.gnu.org/licenses/>.

For commercial licensing, please contact support@quantumnous.com
*/
import { Edit, Plus, Trash2 } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { EmptyState } from '@/components/empty-state'
import { ErrorState } from '@/components/error-state'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import {
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from '@/components/ui/card'
import { Skeleton } from '@/components/ui/skeleton'
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table'
import {
  modelLabCaseTitle,
  modelLabCategoryLabel,
  modelLabEvaluatorLabel,
} from '@/features/model-lab/lib/display'
import type { ModelLabCase } from '@/features/model-lab/types'

export function ModelLabAdminCasesCard(props: {
  cases: ModelLabCase[]
  loading: boolean
  failed: boolean
  onRetry: () => void
  onCreate: () => void
  onEdit: (item: ModelLabCase) => void
  onDelete: (item: ModelLabCase) => void
}) {
  const { t } = useTranslation()
  return (
    <Card>
      <CardHeader>
        <div className='flex items-center justify-between gap-2'>
          <div>
            <CardTitle className='text-base'>
              {t('Degradation Benchmark Cases')}
            </CardTitle>
            <CardDescription>
              {t(
                'Built-in and custom questions used for degradation testing. Built-in cases can be customized or disabled.'
              )}
            </CardDescription>
          </div>
          <Button type='button' size='sm' onClick={props.onCreate}>
            <Plus className='mr-1.5 size-4' />
            {t('New Case')}
          </Button>
        </div>
      </CardHeader>
      <CardContent className='overflow-x-auto'>
        {props.failed && (
          <ErrorState
            title={t('Failed to load degradation cases')}
            onRetry={props.onRetry}
            className='min-h-0 py-6'
          />
        )}
        {!props.failed && props.loading && (
          <div className='space-y-2 py-2' aria-hidden='true'>
            {Array.from({ length: 4 }, (_, index) => (
              <Skeleton key={index} className='h-10 w-full' />
            ))}
          </div>
        )}
        {!props.failed && !props.loading && props.cases.length === 0 && (
          <EmptyState
            title={t('No degradation cases found')}
            className='min-h-0 py-6'
          />
        )}
        {!props.failed && !props.loading && props.cases.length > 0 && (
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>{t('Title')}</TableHead>
                <TableHead>{t('Category')}</TableHead>
                <TableHead>{t('Evaluator')}</TableHead>
                <TableHead>{t('Scope')}</TableHead>
                <TableHead>{t('Status')}</TableHead>
                <TableHead className='text-right'>{t('Actions')}</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {props.cases.map((item) => (
                <TableRow key={item.id}>
                  <TableCell>
                    <div className='font-medium'>
                      {modelLabCaseTitle(item.title, t)}
                    </div>
                    <div className='text-muted-foreground font-mono text-xs'>
                      {item.case_key}
                    </div>
                  </TableCell>
                  <TableCell>
                    <Badge variant='outline'>
                      {modelLabCategoryLabel(item.category, t)}
                    </Badge>
                  </TableCell>
                  <TableCell className='font-mono text-xs'>
                    {modelLabEvaluatorLabel(item.evaluator_type, t)}
                  </TableCell>
                  <TableCell>
                    <div className='flex flex-wrap gap-1'>
                      {item.include_in_board && (
                        <Badge variant='secondary'>{t('Board')}</Badge>
                      )}
                      {item.allow_self_test && (
                        <Badge variant='secondary'>{t('Self-Test')}</Badge>
                      )}
                    </div>
                  </TableCell>
                  <TableCell>
                    <Badge variant={item.enabled ? 'default' : 'outline'}>
                      {item.enabled ? t('Enabled') : t('Disabled')}
                    </Badge>
                  </TableCell>
                  <TableCell className='text-right'>
                    <div className='flex justify-end gap-1'>
                      <Button
                        size='icon'
                        variant='ghost'
                        aria-label={t('Edit')}
                        onClick={() => props.onEdit(item)}
                      >
                        <Edit className='size-4' />
                      </Button>
                      {item.source !== 'builtin' && (
                        <Button
                          size='icon'
                          variant='ghost'
                          aria-label={t('Delete')}
                          onClick={() => props.onDelete(item)}
                        >
                          <Trash2 className='text-destructive size-4' />
                        </Button>
                      )}
                    </div>
                  </TableCell>
                </TableRow>
              ))}
            </TableBody>
          </Table>
        )}
      </CardContent>
    </Card>
  )
}
