variable "cluster_name" {
  type = string
}

variable "subnet_ids" {
  type = list(string)
}

variable "worker_ami_id" {
  type = string
}

variable "cluster_role_arn" {
  type = string
}

variable "node_role_arn" {
  type = string
}

resource "aws_eks_cluster" "app" {
  name     = var.cluster_name
  role_arn = var.cluster_role_arn

  vpc_config {
    subnet_ids              = var.subnet_ids
    endpoint_private_access = true
    endpoint_public_access  = false
  }
}

resource "aws_launch_template" "workers" {
  name_prefix = "${var.cluster_name}-"
  image_id    = var.worker_ami_id

  # Custom AL2023 EKS images need the cluster connection details for nodeadm.
  user_data = base64encode(<<-MIME
    MIME-Version: 1.0
    Content-Type: multipart/mixed; boundary="NODE"

    --NODE
    Content-Type: application/node.eks.aws

    ---
    apiVersion: node.eks.aws/v1alpha1
    kind: NodeConfig
    spec:
      cluster:
        name: ${aws_eks_cluster.app.name}
        apiServerEndpoint: ${aws_eks_cluster.app.endpoint}
        certificateAuthority: ${aws_eks_cluster.app.certificate_authority[0].data}
        cidr: ${aws_eks_cluster.app.kubernetes_network_config[0].service_ipv4_cidr}
    --NODE--
  MIME
  )
}

resource "aws_eks_node_group" "workers" {
  cluster_name    = aws_eks_cluster.app.name
  node_group_name = "workers"
  node_role_arn   = var.node_role_arn
  subnet_ids      = var.subnet_ids
  instance_types  = ["m6i.large"]

  launch_template {
    id      = aws_launch_template.workers.id
    version = tostring(aws_launch_template.workers.latest_version)
  }

  scaling_config {
    desired_size = 2
    min_size     = 2
    max_size     = 4
  }
}

output "cluster_name" {
  value      = aws_eks_cluster.app.name
  depends_on = [aws_eks_node_group.workers]
}
