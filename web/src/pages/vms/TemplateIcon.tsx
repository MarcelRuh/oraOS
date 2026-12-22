import { Icon } from '../../components/icons'
import debian from './debian-linux.svg'
import windows from './windows-11.svg'
import type { VmTemplate } from './types'

export function TemplateIcon({ template }: { template: VmTemplate }) {
  if (template === 'debian13')
    return <img src={debian} alt="" className="size-6 shrink-0 rounded-md object-contain dark:bg-white dark:p-0.5" />
  if (template === 'windows11')
    return <img src={windows} alt="" className="size-6 shrink-0" />
  return <Icon name="vm" className="size-6 shrink-0 text-brand-600 dark:text-brand-400" />
}
