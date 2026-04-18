terraform {
  required_version = ">= 1.6"
  required_providers {
    aws = {
      source  = "hashicorp/aws"
      version = "~> 5.70"
    }
    tls = {
      source  = "hashicorp/tls"
      version = "~> 4.0"
    }
    local = {
      source  = "hashicorp/local"
      version = "~> 2.5"
    }
  }
}

provider "aws" {
  profile = var.aws_profile
  region  = var.region
}

variable "aws_profile" {
  type    = string
  default = "pocket-abhay"
}

variable "region" {
  type    = string
  default = "ap-southeast-2"
}

variable "availability_zone" {
  type    = string
  default = "ap-southeast-2a"
}

variable "instance_type" {
  type    = string
  default = "c5n.metal"
}

variable "spot_max_price" {
  type    = string
  default = "1.80"
}

variable "allowed_ssh_cidr" {
  type        = string
  description = "CIDR allowed to reach SSH + hostagent (:22 + :9000). REQUIRED — must match your current public IP. Typically passed as -var='allowed_ssh_cidr=$(curl -s https://checkip.amazonaws.com)/32'."
  # No default — stale hardcoded IPs caused SSH timeouts in two prior sessions.
}

variable "project" {
  type    = string
  default = "blaze"
}

data "aws_ami" "ubuntu" {
  most_recent = true
  owners      = ["099720109477"]

  filter {
    name   = "name"
    values = ["ubuntu/images/hvm-ssd*/ubuntu-jammy-22.04-amd64-server-*"]
  }

  filter {
    name   = "architecture"
    values = ["x86_64"]
  }

  filter {
    name   = "root-device-type"
    values = ["ebs"]
  }

  filter {
    name   = "virtualization-type"
    values = ["hvm"]
  }
}

data "aws_vpc" "default" {
  default = true
}

data "aws_subnet" "default_az" {
  availability_zone = var.availability_zone
  vpc_id            = data.aws_vpc.default.id
  default_for_az    = true
}

resource "tls_private_key" "ssh" {
  algorithm = "ED25519"
}

resource "local_sensitive_file" "ssh_private_key" {
  content         = tls_private_key.ssh.private_key_openssh
  filename        = "${path.module}/blaze-dev.pem"
  file_permission = "0600"
}

resource "aws_key_pair" "blaze" {
  key_name   = "${var.project}-dev"
  public_key = tls_private_key.ssh.public_key_openssh

  tags = {
    Project = var.project
  }
}

resource "aws_security_group" "blaze" {
  name        = "${var.project}-dev"
  description = "blaze dev host: SSH in from ops IP, all egress"
  vpc_id      = data.aws_vpc.default.id

  ingress {
    description = "SSH"
    from_port   = 22
    to_port     = 22
    protocol    = "tcp"
    cidr_blocks = [var.allowed_ssh_cidr]
  }

  ingress {
    description = "blaze hostagent HTTP (bearer-auth)"
    from_port   = 9000
    to_port     = 9000
    protocol    = "tcp"
    cidr_blocks = [var.allowed_ssh_cidr]
  }

  egress {
    from_port        = 0
    to_port          = 0
    protocol         = "-1"
    cidr_blocks      = ["0.0.0.0/0"]
    ipv6_cidr_blocks = ["::/0"]
  }

  tags = {
    Name    = "${var.project}-dev"
    Project = var.project
  }
}

resource "aws_spot_instance_request" "blaze_host" {
  ami                            = data.aws_ami.ubuntu.id
  instance_type                  = var.instance_type
  key_name                       = aws_key_pair.blaze.key_name
  subnet_id                      = data.aws_subnet.default_az.id
  vpc_security_group_ids         = [aws_security_group.blaze.id]
  associate_public_ip_address    = true
  spot_price                     = var.spot_max_price
  spot_type                      = "persistent"
  instance_interruption_behavior = "stop"
  wait_for_fulfillment           = true

  root_block_device {
    volume_size           = 100
    volume_type           = "gp3"
    iops                  = 3000
    throughput            = 125
    delete_on_termination = true
    encrypted             = true
  }

  user_data = <<-EOF
    #!/bin/bash
    set -euxo pipefail
    export DEBIAN_FRONTEND=noninteractive
    # iptables-persistent.postinst otherwise blocks forever on a debconf prompt.
    echo 'iptables-persistent iptables-persistent/autosave_v4 boolean false' | debconf-set-selections
    echo 'iptables-persistent iptables-persistent/autosave_v6 boolean false' | debconf-set-selections
    apt-get update
    apt-get install -yq curl ca-certificates bridge-utils iptables-persistent jq build-essential uidmap
    echo "blaze-host-ready $(date -u +%FT%TZ)" > /var/log/blaze-bootstrap.log
  EOF

  tags = {
    Name    = "${var.project}-dev-m0.3"
    Project = var.project
    Purpose = "firecracker-host"
  }
}

resource "aws_ec2_tag" "host_tag_name" {
  resource_id = aws_spot_instance_request.blaze_host.spot_instance_id
  key         = "Name"
  value       = "${var.project}-dev-m0.3"
}

output "instance_id" {
  value = aws_spot_instance_request.blaze_host.spot_instance_id
}

output "public_ip" {
  value = aws_spot_instance_request.blaze_host.public_ip
}

output "public_dns" {
  value = aws_spot_instance_request.blaze_host.public_dns
}

output "ssh_command" {
  value = "ssh -i ${local_sensitive_file.ssh_private_key.filename} ubuntu@${aws_spot_instance_request.blaze_host.public_ip}"
}

output "hostagent_url" {
  value = "http://${aws_spot_instance_request.blaze_host.public_ip}:9000"
}

output "ami_id" {
  value = data.aws_ami.ubuntu.id
}

output "spot_price_cap" {
  value = var.spot_max_price
}
