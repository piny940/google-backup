resource "aws_ecs_cluster" "backup" {
  name = "google-backup"
}

resource "aws_cloudwatch_log_group" "backup" {
  name              = "/ecs/google-backup"
  retention_in_days = 30
}

resource "aws_ecs_task_definition" "backup" {
  family                   = "google-backup"
  requires_compatibilities = ["FARGATE"]
  network_mode             = "awsvpc"
  cpu                      = 1024
  memory                   = 4096
  execution_role_arn       = aws_iam_role.ecs_execution.arn
  task_role_arn            = aws_iam_role.ecs_task.arn

  runtime_platform {
    operating_system_family = "LINUX"
    cpu_architecture        = "X86_64"
  }

  ephemeral_storage {
    size_in_gib = 120
  }

  container_definitions = jsonencode([
    {
      name       = "backup"
      image      = "ghcr.io/piny940/google-backup:latest"
      essential  = true
      entryPoint = ["sh", "-c"]
      command = [
        "printf '%s' \"$GOOGLE_OAUTH_CREDENTIAL\" > /tmp/google_credentials.json && exec google-backup myself",
      ]
      environment = [
        {
          name  = "GOOGLE_APPLICATION_CREDENTIALS"
          value = "/tmp/google_credentials.json"
        },
      ]
      secrets = [
        {
          name      = "GOOGLE_OAUTH_CREDENTIAL"
          valueFrom = "arn:aws:ssm:us-east-1:891377239454:parameter/my_google_credential"
        },
        {
          name      = "SLACK_WEBHOOK_URL"
          valueFrom = "arn:aws:ssm:us-east-1:891377239454:parameter/google_backup_slack_webhook_url"
        },
      ]
      logConfiguration = {
        logDriver = "awslogs"
        options = {
          awslogs-group         = aws_cloudwatch_log_group.backup.name
          awslogs-region        = "us-east-1"
          awslogs-stream-prefix = "backup"
        }
      }
    },
  ])
}
