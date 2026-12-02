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
import { useId, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { IconGithub } from '@/assets/brand-icons/icon-github'
import { buttonVariants } from '@/components/ui/button'
import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from '@/components/ui/tooltip'

export function SourceCodeLink() {
  const { t } = useTranslation()
  const tooltipId = useId()
  const [showDescription, setShowDescription] = useState(false)

  return (
    <Tooltip onOpenChange={setShowDescription}>
      <TooltipTrigger
        aria-describedby={showDescription ? tooltipId : undefined}
        render={
          <a
            href='https://github.com/shtabium/newapi'
            target='_blank'
            rel='noopener noreferrer'
            aria-label={t('Source code on GitHub')}
            className={buttonVariants({
              variant: 'ghost',
              size: 'icon',
              className: 'text-muted-foreground',
            })}
          />
        }
      >
        <IconGithub aria-hidden='true' />
      </TooltipTrigger>
      <TooltipContent
        id={tooltipId}
        role='tooltip'
        side='bottom'
        sideOffset={6}
      >
        {t('The source code for this version is licensed under AGPL v3.')}
      </TooltipContent>
    </Tooltip>
  )
}
