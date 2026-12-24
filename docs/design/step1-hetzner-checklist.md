# Task 1.1 checklist: the Hetzner server

For you to do. I never see your account, passwords or keys. Draft, 2026-12-23, not committed.
Things marked (check) I could not confirm; trust what Hetzner's order page shows.

## Before you start

- Hetzner needs an account with a card or PayPal, and may ask for ID verification (check). Billing is hourly, capped at the monthly price.
- Price: about EUR 10.10 a month for CX33 plus EUR 0.50 for the IPv4 address, excluding VAT (check: prices rose on 15 June 2026 and sources disagree).
- Location: pick the one closest to your demo audience (Falkenstein, Nuremberg or Helsinki in the EU; Ashburn or Hillsboro in the US, where prices differ) (check).

## Create the server

1. On your own machine, make a key used only for this server:
   `ssh-keygen -t ed25519 -f ~/.ssh/invoiceflow-demo -C invoiceflow-demo`
   You paste the public file (`invoiceflow-demo.pub`) into Hetzner. Never share the other file.
2. Cloud Console: new project (name it invoiceflow-demo), then Add server.
3. Image: Ubuntu 24.04. Type: Shared vCPU, x86, CX33 (4 vCPU, 8 GB). If CX33 is not offered at your location, pick the nearest x86 plan with 4 vCPU and 8 GB and tell me.
4. Networking: public IPv4 on. IPv6 optional.
5. SSH key: add the public key from step 1.
6. Backups: leave Hetzner's paid server backups off for now (we do our own Postgres dumps in task 1.12).
7. Firewall: create one and attach it. Allow incoming TCP 80 and 443 from anywhere, and TCP 22 only from your own IP address.
8. Name it invoiceflow-demo and create it.

## When it is running, paste me this (no keys)

- The public IP address and the location.
- Over SSH (`ssh -i ~/.ssh/invoiceflow-demo root@<ip>`), the output of: `uname -m`, `lsb_release -d`, `nproc`, `free -h`, `df -h /`.
- Whether the firewall allows 80 and 443.

Then we do task 1.2 (DNS) and task 1.3 (k3s).
