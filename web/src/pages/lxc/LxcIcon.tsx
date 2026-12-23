import { Icon } from '../../components/icons'
import debian from '../vms/debian-linux.svg'
import alpine from './alpine-linux.svg'
import fedora from './fedora-linux.svg'
import ubuntu from './ubuntu-linux.svg'

const logos: Record<string, string> = { debian, ubuntu, alpine, fedora }

// Logo der Distribution; eigene und unbekannte Vorlagen zeigen das allgemeine Symbol. Der Name steht immer daneben.
export function LxcIcon({ template, className = 'size-6' }: { template: string; className?: string }) {
  const logo = logos[template]
  return logo ? (
    <img src={logo} alt="" className={`${className} shrink-0 rounded-md object-contain dark:bg-white dark:p-0.5`} />
  ) : (
    <Icon name="vm" className={`${className} shrink-0 text-brand-600 dark:text-brand-400`} />
  )
}
